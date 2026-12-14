// Package mcp is an optional Model Context Protocol server (JSON-RPC 2.0 over
// HTTP POST) for authorised automation and AI tooling.
//
//   - Disabled unless site setting mcp_enabled is true.
//   - Only API tokens flagged "mcp" may call it; tools are filtered by the
//     token's scopes (read tools need :read, write tools need mcp:write too).
//   - High-risk tools return an impact preview unless called with confirm=true.
//   - Every call is audited.
package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/cascade"
	"mahiru/internal/deps"
	"mahiru/internal/model"
	"mahiru/internal/node"
	"mahiru/internal/user"
	"mahiru/internal/version"
)

type module struct{ d *deps.Deps }

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	perm        string
	write       bool
	risky       bool
	run         func(m *module, c *gin.Context, args map[string]any) (any, error)
}

func obj(props map[string]any, req ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(req) > 0 {
		s["required"] = req
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

var tools = []tool{
	{Name: "mahiru_list_servers", Description: "List servers with status, region and agent version.", InputSchema: obj(map[string]any{}), perm: "servers:read",
		run: func(m *module, c *gin.Context, _ map[string]any) (any, error) {
			var ss []model.Server
			m.d.DB.Select("id", "name", "status", "region", "maintenance", "agent_version", "last_heartbeat_at", "applied_revision", "desired_revision").Order("name").Find(&ss)
			return ss, nil
		}},
	{Name: "mahiru_server_state", Description: "Desired vs applied configuration state of one server.", InputSchema: obj(map[string]any{"server_id": str("server id")}, "server_id"), perm: "servers:read",
		run: func(m *module, c *gin.Context, a map[string]any) (any, error) {
			var s model.Server
			if err := m.d.DB.Where("id = ?", a["server_id"]).Take(&s).Error; err != nil {
				return nil, fmt.Errorf("server not found")
			}
			online, via := m.d.Hub.Online(s.ID)
			return map[string]any{"desired_revision": s.DesiredRevision, "applied_revision": s.AppliedRevision, "in_sync": s.DesiredDigest == s.AppliedDigest,
				"last_apply_error": s.LastApplyError, "online": online, "via": via}, nil
		}},
	{Name: "mahiru_list_nodes", Description: "List logical nodes with health and latency.", InputSchema: obj(map[string]any{}), perm: "nodes:read",
		run: func(m *module, c *gin.Context, _ map[string]any) (any, error) {
			var ns []model.Node
			m.d.DB.Select("id", "name", "type", "region", "health", "latency_ms", "enabled", "maintenance").Order("sort").Find(&ns)
			return ns, nil
		}},
	{Name: "mahiru_find_users", Description: "Search users by username (no credentials are returned).", InputSchema: obj(map[string]any{"query": str("username fragment")}, "query"), perm: "users:read",
		run: func(m *module, c *gin.Context, a map[string]any) (any, error) {
			q, _ := a["query"].(string)
			var us []model.User
			m.d.DB.Select("id", "username", "status", "group_id", "last_active_at").Where("username LIKE ?", "%"+q+"%").Limit(50).Find(&us)
			var out []map[string]any
			for _, u := range us {
				ents, _ := user.EntitlementViews(m.d.DB, u.ID)
				out = append(out, map[string]any{"user": u, "entitlements": ents})
			}
			return out, nil
		}},
	{Name: "mahiru_open_alerts", Description: "Currently firing alerts.", InputSchema: obj(map[string]any{}), perm: "alerts:read",
		run: func(m *module, c *gin.Context, _ map[string]any) (any, error) {
			var evs []model.AlertEvent
			m.d.DB.Where("status = ?", "firing").Order("fired_at desc").Limit(100).Find(&evs)
			return evs, nil
		}},
	{Name: "mahiru_traffic_top", Description: "Top traffic consumers in the last N hours.", InputSchema: obj(map[string]any{"dim": map[string]any{"type": "string", "enum": []string{"user", "node", "server"}}, "hours": map[string]any{"type": "integer"}}, "dim"), perm: "traffic:read",
		run: func(m *module, c *gin.Context, a map[string]any) (any, error) {
			h := 24
			if v, ok := a["hours"].(float64); ok && v > 0 && v <= 24*31 {
				h = int(v)
			}
			type row struct {
				ID   string `json:"id"`
				Up   int64  `json:"up"`
				Down int64  `json:"down"`
			}
			var rows []row
			m.d.DB.Model(&model.TrafficAggregate{}).Where("bucket = ? AND dim = ? AND ts >= ?", "hour", a["dim"], time.Now().UTC().Add(-time.Duration(h)*time.Hour)).
				Select("dim_id AS id, SUM(up) AS up, SUM(down) AS down").Group("dim_id").Order("SUM(up)+SUM(down) DESC").Limit(20).Scan(&rows)
			return rows, nil
		}},
	{Name: "mahiru_resync_server", Description: "Recompile and push the desired configuration to a server.", InputSchema: obj(map[string]any{"server_id": str("server id")}, "server_id"),
		perm: "servers:write", write: true,
		run: func(m *module, c *gin.Context, a map[string]any) (any, error) {
			sid, _ := a["server_id"].(string)
			rev, changed, err := m.d.Desired.Rebuild(c.Request.Context(), sid, "MCP 重新同步")
			if err != nil {
				return nil, err
			}
			return map[string]any{"revision": rev.Revision, "changed": changed}, nil
		}},
	{Name: "mahiru_set_maintenance", Description: "Put a server into or out of maintenance mode.", InputSchema: obj(map[string]any{"server_id": str("server id"), "on": map[string]any{"type": "boolean"}, "confirm": map[string]any{"type": "boolean"}}, "server_id", "on"),
		perm: "servers:write", write: true, risky: true,
		run: func(m *module, c *gin.Context, a map[string]any) (any, error) {
			on, _ := a["on"].(bool)
			sid, _ := a["server_id"].(string)
			if a["confirm"] != true {
				var nodes int64
				m.d.DB.Model(&model.Node{}).Where("server_id = ?", sid).Count(&nodes)
				return map[string]any{"preview": true, "affected_nodes": nodes, "note": "call again with confirm=true to apply"}, nil
			}
			res := m.d.DB.Model(&model.Server{}).Where("id = ?", sid).Update("maintenance", on)
			if res.Error != nil {
				return nil, res.Error
			}
			if res.RowsAffected == 0 {
				return nil, fmt.Errorf("server not found")
			}
			if m.d.Desired != nil {
				m.d.Desired.InvalidateAll()
			}
			if m.d.Bus != nil {
				m.d.Bus.Publish("resource.servers", map[string]any{"id": sid, "action": "update"})
			}
			return nil, nil
		}},
	{Name: "mahiru_delete_node", Description: "Delete a node (shows references first).", InputSchema: obj(map[string]any{"node_id": str("node id"), "confirm": map[string]any{"type": "boolean"}}, "node_id"),
		perm: "nodes:write", write: true, risky: true,
		run: func(m *module, c *gin.Context, a map[string]any) (any, error) {
			nid, _ := a["node_id"].(string)
			refs, _ := node.References(m.d.DB, nid)
			var users int64
			m.d.DB.Model(&model.UserCredential{}).Where("node_id = ?", nid).Count(&users)
			if a["confirm"] != true || len(refs) > 0 {
				return map[string]any{"preview": true, "references": refs, "users_with_credentials": users,
					"note": "deletion requires no references and confirm=true; plans, groups and routing through the node are unlinked automatically"}, nil
			}
			err := m.d.DB.Transaction(func(tx *gorm.DB) error {
				var n model.Node
				if err := tx.Where("id = ?", nid).Take(&n).Error; err != nil {
					return err
				}
				// with what exists only for it, and out of plans, groups and routing
				_, err := cascade.DeleteNode(tx, &n)
				return err
			})
			if err == nil {
				if m.d.Desired != nil {
					m.d.Desired.InvalidateAll()
				}
				if m.d.Bus != nil {
					m.d.Bus.Publish("resource.nodes", map[string]any{"id": nid, "action": "delete"})
				}
			}
			return map[string]any{"deleted": err == nil}, err
		}},
}

// Register mounts POST /mcp.
func Register(d *deps.Deps) {
	m := &module{d: d}
	d.Root.POST("/mcp", d.Auth.RequireAdmin(), m.serve)
}

func rpcErr(c *gin.Context, id json.RawMessage, code int, msg string) {
	c.JSON(200, gin.H{"jsonrpc": "2.0", "id": id, "error": gin.H{"code": code, "message": msg}})
}

func (m *module) serve(c *gin.Context) {
	if !m.d.Settings.Site().MCPEnabled {
		c.JSON(404, gin.H{"error": gin.H{"code": "not_found", "message": "MCP is disabled"}})
		return
	}
	p := auth.FromGin(c)
	var tok model.APIToken
	if p.TokenID == "" || m.d.DB.Where("id = ?", p.TokenID).Take(&tok).Error != nil || !tok.MCP {
		c.JSON(403, gin.H{"error": gin.H{"code": "forbidden", "message": "an API token with MCP access is required"}})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	var req rpcReq
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		rpcErr(c, nil, -32700, "parse error")
		return
	}
	allowed := func(t tool) bool {
		if !p.Has(t.perm) {
			return false
		}
		return !t.write || p.Has("mcp:write")
	}
	switch req.Method {
	case "initialize":
		c.JSON(200, gin.H{"jsonrpc": "2.0", "id": req.ID, "result": gin.H{"protocolVersion": "2025-06-18",
			"capabilities": gin.H{"tools": gin.H{"listChanged": false}}, "serverInfo": gin.H{"name": "mahiru", "version": version.Version}}})
	case "notifications/initialized":
		c.Status(202)
	case "ping":
		c.JSON(200, gin.H{"jsonrpc": "2.0", "id": req.ID, "result": gin.H{}})
	case "tools/list":
		var list []tool
		for _, t := range tools {
			if allowed(t) {
				list = append(list, t)
			}
		}
		c.JSON(200, gin.H{"jsonrpc": "2.0", "id": req.ID, "result": gin.H{"tools": list}})
	case "tools/call":
		var in struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if json.Unmarshal(req.Params, &in) != nil {
			rpcErr(c, req.ID, -32602, "invalid params")
			return
		}
		var t *tool
		for i := range tools {
			if tools[i].Name == in.Name {
				t = &tools[i]
			}
		}
		if t == nil || !allowed(*t) {
			rpcErr(c, req.ID, -32601, "unknown or forbidden tool")
			return
		}
		res, err := t.run(m, c, in.Arguments)
		argsJSON, _ := json.Marshal(in.Arguments)
		audit.Record(c.Request.Context(), m.d.DB, audit.Entry{Action: "mcp." + in.Name, ResourceType: "mcp", Summary: truncate(string(argsJSON), 400), Err: err})
		if err != nil {
			c.JSON(200, gin.H{"jsonrpc": "2.0", "id": req.ID, "result": gin.H{"isError": true, "content": []gin.H{{"type": "text", "text": err.Error()}}}})
			return
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		c.JSON(200, gin.H{"jsonrpc": "2.0", "id": req.ID, "result": gin.H{"content": []gin.H{{"type": "text", "text": string(b)}}}})
	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			c.Status(202)
			return
		}
		rpcErr(c, req.ID, -32601, "method not found")
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
