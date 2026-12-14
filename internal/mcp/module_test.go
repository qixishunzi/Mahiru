package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/agenthub"
	"mahiru/internal/auth"
	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/internal/version"
	"mahiru/pkg/secret"
)

// mcpEnv is the MCP endpoint behind the real admin authentication, served
// over a local HTTP server.
type mcpEnv struct {
	d   *deps.Deps
	db  *gorm.DB
	srv *httptest.Server
}

func newMCPEnv(t *testing.T) *mcpEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = dir
	bus := events.New()
	st := settings.New(db)
	e := gin.New()
	d := &deps.Deps{Cfg: cfg, DB: db, Bus: bus, Auth: auth.NewService(db, time.Hour, time.Hour), Settings: st,
		Hub: agenthub.New(db, bus), Desired: desired.New(db, st), Root: e}
	Register(d)
	env := &mcpEnv{d: d, db: db, srv: httptest.NewServer(e)}
	t.Cleanup(env.srv.Close)
	env.enable(t, true)
	return env
}

func (env *mcpEnv) enable(t *testing.T, on bool) {
	t.Helper()
	site := env.d.Settings.Site()
	site.MCPEnabled = on
	if err := env.d.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}
}

func (env *mcpEnv) admin(t *testing.T, name string, perms ...string) *model.Admin {
	t.Helper()
	r := model.Role{Name: name + "_role", Permissions: model.J(perms)}
	if err := env.db.Create(&r).Error; err != nil {
		t.Fatal(err)
	}
	a := &model.Admin{Username: name, RoleID: r.ID, Status: model.StatusActive}
	if err := env.db.Create(a).Error; err != nil {
		t.Fatal(err)
	}
	return a
}

func (env *mcpEnv) token(t *testing.T, owner *model.Admin, mcp bool, scopes ...string) string {
	t.Helper()
	tk := &model.APIToken{Name: "t", AdminID: owner.ID, Scopes: model.J(scopes), MCP: mcp}
	plain, err := env.d.Auth.IssueAPIToken(tk)
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// post sends a raw body with the bearer token ("" = none).
func (env *mcpEnv) post(t *testing.T, tok, body string, hdr ...string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest("POST", env.srv.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := env.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, b
}

func (env *mcpEnv) rpc(t *testing.T, tok, method string, params any) rpcResp {
	t.Helper()
	req := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		req["params"] = params
	}
	b, _ := json.Marshal(req)
	code, body := env.post(t, tok, string(b))
	if code != 200 {
		t.Fatalf("%s: HTTP %d %s", method, code, body)
	}
	var r rpcResp
	if err := json.Unmarshal(body, &r); err != nil || r.JSONRPC != "2.0" || string(r.ID) != "1" {
		t.Fatalf("%s: %v %s", method, err, body)
	}
	return r
}

type toolResult struct {
	IsError bool `json:"isError"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// call runs a tool; it returns the text content and whether it is an error.
func (env *mcpEnv) call(t *testing.T, tok, name string, args map[string]any) (string, bool) {
	t.Helper()
	r := env.rpc(t, tok, "tools/call", map[string]any{"name": name, "arguments": args})
	if r.Error != nil {
		t.Fatalf("%s: rpc error %d %s", name, r.Error.Code, r.Error.Message)
	}
	var tr toolResult
	if err := json.Unmarshal(r.Result, &tr); err != nil || len(tr.Content) != 1 || tr.Content[0].Type != "text" {
		t.Fatalf("%s: %v %s", name, err, r.Result)
	}
	return tr.Content[0].Text, tr.IsError
}

// callJSON runs a tool that must succeed and decodes its JSON answer.
func (env *mcpEnv) callJSON(t *testing.T, tok, name string, args map[string]any, out any) {
	t.Helper()
	text, isErr := env.call(t, tok, name, args)
	if isErr {
		t.Fatalf("%s: tool error %s", name, text)
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("%s: %v %s", name, err, text)
	}
}

func (env *mcpEnv) toolNames(t *testing.T, tok string) []string {
	t.Helper()
	r := env.rpc(t, tok, "tools/list", nil)
	var res struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(r.Result, &res); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		if tl.Description == "" || tl.InputSchema["type"] != "object" {
			t.Fatalf("tool %s is not described: %+v", tl.Name, tl)
		}
		names = append(names, tl.Name)
	}
	sort.Strings(names)
	return names
}

var readScopes = []string{"servers:read", "nodes:read", "users:read", "alerts:read", "traffic:read"}

var readTools = []string{"mahiru_find_users", "mahiru_list_nodes", "mahiru_list_servers", "mahiru_open_alerts", "mahiru_server_state", "mahiru_traffic_top"}

var allTools = []string{"mahiru_delete_node", "mahiru_find_users", "mahiru_list_nodes", "mahiru_list_servers", "mahiru_open_alerts",
	"mahiru_resync_server", "mahiru_server_state", "mahiru_set_maintenance", "mahiru_traffic_top"}

func TestProtocol(t *testing.T) {
	env := newMCPEnv(t)
	root := env.admin(t, "root", "*")
	tok := env.token(t, root, true, readScopes...)

	r := env.rpc(t, tok, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}})
	var init struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools map[string]any `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if r.Error != nil || json.Unmarshal(r.Result, &init) != nil || init.ProtocolVersion != "2025-06-18" ||
		init.ServerInfo.Name != "mahiru" || init.ServerInfo.Version != version.Version || init.Capabilities.Tools == nil {
		t.Fatalf("initialize: %+v %s", r.Error, r.Result)
	}
	if r := env.rpc(t, tok, "ping", nil); r.Error != nil || string(r.Result) != "{}" {
		t.Fatalf("ping: %+v %s", r.Error, r.Result)
	}
	// string ids are echoed as they came
	_, body := env.post(t, tok, `{"jsonrpc":"2.0","id":"abc","method":"ping"}`)
	if !strings.Contains(string(body), `"id":"abc"`) {
		t.Fatalf("string id: %s", body)
	}
	// notifications get no JSON-RPC answer
	for _, m := range []string{"notifications/initialized", "notifications/cancelled"} {
		code, body := env.post(t, tok, `{"jsonrpc":"2.0","method":"`+m+`"}`)
		if code != http.StatusAccepted || len(body) != 0 {
			t.Fatalf("%s: %d %s", m, code, body)
		}
	}
	if r := env.rpc(t, tok, "resources/list", nil); r.Error == nil || r.Error.Code != -32601 {
		t.Fatalf("unknown method: %+v", r.Error)
	}
	code, body := env.post(t, tok, `{"jsonrpc":`)
	var pe rpcResp
	if code != 200 || json.Unmarshal(body, &pe) != nil || pe.Error == nil || pe.Error.Code != -32700 || string(pe.ID) != "null" {
		t.Fatalf("parse error: %d %s", code, body)
	}
	if r := env.rpc(t, tok, "tools/call", "not an object"); r.Error == nil || r.Error.Code != -32602 {
		t.Fatalf("invalid params: %+v", r.Error)
	}
	if r := env.rpc(t, tok, "tools/call", map[string]any{"name": "mahiru_rm_rf"}); r.Error == nil || r.Error.Code != -32601 {
		t.Fatalf("unknown tool: %+v", r.Error)
	}
}

// Only API tokens flagged for MCP get in, and only while MCP is enabled.
func TestAccess(t *testing.T) {
	env := newMCPEnv(t)
	root := env.admin(t, "root", "*")
	good := env.token(t, root, true, readScopes...)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	if code, _ := env.post(t, good, ping); code != 200 {
		t.Fatalf("mcp token: %d", code)
	}
	if code, _ := env.post(t, "", ping); code != 401 {
		t.Fatalf("no credentials: %d", code)
	}
	if code, _ := env.post(t, "mht_not-a-real-token", ping); code != 401 {
		t.Fatalf("unknown token: %d", code)
	}
	if code, body := env.post(t, env.token(t, root, false, readScopes...), ping); code != 403 || !strings.Contains(string(body), "MCP access") {
		t.Fatalf("token without MCP: %d %s", code, body)
	}
	// revoked
	revoked := env.token(t, root, true, readScopes...)
	env.db.Model(&model.APIToken{}).Where("token_hash = ?", auth.HashToken(revoked)).Update("revoked_at", time.Now().UTC())
	if code, _ := env.post(t, revoked, ping); code != 401 {
		t.Fatalf("revoked: %d", code)
	}
	// a disabled owner
	off := env.admin(t, "off", "*")
	offTok := env.token(t, off, true, readScopes...)
	env.db.Model(off).Update("status", model.StatusDisabled)
	if code, _ := env.post(t, offTok, ping); code != 401 {
		t.Fatalf("disabled owner: %d", code)
	}
	// a browser session is not an API token
	sess := &model.Session{SubjectKind: auth.KindAdmin, SubjectID: root.ID, TokenHash: auth.HashToken("cookie-token"), CSRFToken: "csrf",
		ExpiresAt: time.Now().UTC().Add(time.Hour), LastSeenAt: time.Now().UTC()}
	if err := env.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	code, body := env.post(t, "", ping, "Cookie", auth.AdminCookie+"=cookie-token", "X-CSRF-Token", "csrf")
	if code != 403 || !strings.Contains(string(body), "API token with MCP access is required") {
		t.Fatalf("session: %d %s", code, body)
	}
	env.enable(t, false)
	if code, body := env.post(t, good, ping); code != 404 || !strings.Contains(string(body), "MCP is disabled") {
		t.Fatalf("disabled: %d %s", code, body)
	}
}

// Tools are filtered by the token's effective permissions (role ∩ scopes);
// write tools also need mcp:write.
func TestToolRBAC(t *testing.T) {
	env := newMCPEnv(t)
	root := env.admin(t, "root", "*")
	observer := env.admin(t, "observer", "servers:read", "nodes:read", "users:read", "alerts:read", "traffic:read")
	srv := model.Server{Name: "s1"}
	env.db.Create(&srv)
	n := model.Node{Name: "n1", Type: "vless", Enabled: true}
	env.db.Create(&n)

	full := env.token(t, root, true, append(readScopes, "servers:write", "nodes:write", "mcp:write")...)
	if got := env.toolNames(t, full); strings.Join(got, ",") != strings.Join(allTools, ",") {
		t.Fatalf("full: %v", got)
	}
	readOnly := env.token(t, root, true, readScopes...)
	if got := env.toolNames(t, readOnly); strings.Join(got, ",") != strings.Join(readTools, ",") {
		t.Fatalf("read-only: %v", got)
	}
	// write scopes without mcp:write: still read-only through MCP
	noMCPWrite := env.token(t, root, true, "servers:write", "nodes:write")
	if got := env.toolNames(t, noMCPWrite); strings.Join(got, ",") != "mahiru_list_nodes,mahiru_list_servers,mahiru_server_state" {
		t.Fatalf("no mcp:write: %v", got)
	}
	// scopes beyond the owner's role give nothing
	limited := env.token(t, observer, true, "servers:write", "nodes:write", "mcp:write", "users:read")
	if got := env.toolNames(t, limited); strings.Join(got, ",") != "mahiru_find_users" {
		t.Fatalf("observer: %v", got)
	}
	nothing := env.token(t, root, true, "settings:read")
	if got := env.toolNames(t, nothing); len(got) != 0 {
		t.Fatalf("unrelated scope: %v", got)
	}

	// calling a hidden tool is refused, and nothing changes
	for _, c := range []struct {
		tok  string
		name string
		args map[string]any
	}{
		{readOnly, "mahiru_set_maintenance", map[string]any{"server_id": srv.ID, "on": true, "confirm": true}},
		{noMCPWrite, "mahiru_delete_node", map[string]any{"node_id": n.ID, "confirm": true}},
		{limited, "mahiru_set_maintenance", map[string]any{"server_id": srv.ID, "on": true, "confirm": true}},
		{limited, "mahiru_list_servers", nil},
		{nothing, "mahiru_open_alerts", nil},
	} {
		r := env.rpc(t, c.tok, "tools/call", map[string]any{"name": c.name, "arguments": c.args})
		if r.Error == nil || r.Error.Code != -32601 || r.Error.Message != "unknown or forbidden tool" {
			t.Fatalf("%s: %+v %s", c.name, r.Error, r.Result)
		}
	}
	var s model.Server
	env.db.Take(&s, "id = ?", srv.ID)
	var nodes int64
	env.db.Model(&model.Node{}).Count(&nodes)
	if s.Maintenance || nodes != 1 {
		t.Fatal("a forbidden call changed something")
	}
}

func TestReadTools(t *testing.T) {
	env := newMCPEnv(t)
	root := env.admin(t, "root", "*")
	tok := env.token(t, root, true, readScopes...)
	db := env.db
	now := time.Now().UTC()

	// servers
	s1 := model.Server{Name: "b-srv", Status: "online", Region: "jp", AgentVersion: "v0.1.0", DesiredRevision: 3, AppliedRevision: 2,
		DesiredDigest: "d3", AppliedDigest: "d2", LastApplyError: "port in use"}
	s2 := model.Server{Name: "a-srv", Status: "offline", DesiredDigest: "x", AppliedDigest: "x"}
	db.Create(&s1)
	db.Create(&s2)
	var servers []map[string]any
	env.callJSON(t, tok, "mahiru_list_servers", map[string]any{}, &servers)
	if len(servers) != 2 || servers[0]["name"] != "a-srv" || servers[1]["name"] != "b-srv" || servers[1]["region"] != "jp" || servers[1]["agent_version"] != "v0.1.0" {
		t.Fatalf("servers %v", servers)
	}
	var state map[string]any
	env.callJSON(t, tok, "mahiru_server_state", map[string]any{"server_id": s1.ID}, &state)
	if state["desired_revision"] != float64(3) || state["applied_revision"] != float64(2) || state["in_sync"] != false ||
		state["last_apply_error"] != "port in use" || state["online"] != false || state["via"] != "" {
		t.Fatalf("state %v", state)
	}
	env.callJSON(t, tok, "mahiru_server_state", map[string]any{"server_id": s2.ID}, &state)
	if state["in_sync"] != true {
		t.Fatalf("in sync %v", state)
	}
	for _, args := range []map[string]any{{"server_id": "srv_missing"}, {}, {"server_id": 42}} {
		if text, isErr := env.call(t, tok, "mahiru_server_state", args); !isErr || text != "server not found" {
			t.Fatalf("%v: %q %v", args, text, isErr)
		}
	}

	// nodes, by sort order
	db.Create(&model.Node{Name: "second", Type: "vless", Sort: 2, Health: "unhealthy", Enabled: true})
	db.Create(&model.Node{Name: "first", Type: "trojan", Sort: 1, Health: "healthy", LatencyMs: 12, Enabled: true})
	var nodes []map[string]any
	env.callJSON(t, tok, "mahiru_list_nodes", nil, &nodes)
	if len(nodes) != 2 || nodes[0]["name"] != "first" || nodes[0]["latency_ms"] != float64(12) || nodes[1]["health"] != "unhealthy" {
		t.Fatalf("nodes %v", nodes)
	}

	// users: no credentials in the answer
	hash, _ := auth.HashPassword("Secret-password-1")
	alice := model.User{Username: "alice", PasswordHash: hash, Status: model.StatusActive}
	db.Create(&alice)
	db.Create(&model.User{Username: "bob", PasswordHash: hash, Status: model.StatusActive})
	db.Create(&model.UserEntitlement{UserID: alice.ID, Snapshot: model.J(model.PlanSnapshot{Name: "Pro"}), TrafficLimit: 1 << 30, StartsAt: now, Status: model.EntActive})
	text, isErr := env.call(t, tok, "mahiru_find_users", map[string]any{"query": "lic"})
	if isErr || strings.Contains(text, hash) || strings.Contains(text, "password") {
		t.Fatalf("find users leaks: %s", text)
	}
	var found []struct {
		User         map[string]any   `json:"user"`
		Entitlements []map[string]any `json:"entitlements"`
	}
	if err := json.Unmarshal([]byte(text), &found); err != nil || len(found) != 1 || found[0].User["username"] != "alice" ||
		len(found[0].Entitlements) != 1 || found[0].Entitlements[0]["plan_name"] != "Pro" {
		t.Fatalf("find users: %v %s", err, text)
	}
	if text, _ := env.call(t, tok, "mahiru_find_users", map[string]any{"query": "nobody"}); text != "null" {
		t.Fatalf("no match: %s", text)
	}

	// alerts: firing only, newest first
	db.Create(&model.AlertEvent{Severity: "warning", Subject: "older", Status: "firing", FiredAt: now.Add(-time.Hour)})
	db.Create(&model.AlertEvent{Severity: "critical", Subject: "newer", Status: "firing", FiredAt: now})
	db.Create(&model.AlertEvent{Severity: "critical", Subject: "done", Status: "resolved", FiredAt: now})
	var alerts []map[string]any
	env.callJSON(t, tok, "mahiru_open_alerts", nil, &alerts)
	if len(alerts) != 2 || alerts[0]["subject"] != "newer" || alerts[1]["subject"] != "older" {
		t.Fatalf("alerts %v", alerts)
	}

	// traffic: hourly buckets of one dimension in the window, largest first
	hour := now.Truncate(time.Hour)
	for _, a := range []model.TrafficAggregate{
		{Bucket: "hour", Dim: "user", DimID: "usr_a", TS: hour, Up: 100, Down: 100},
		{Bucket: "hour", Dim: "user", DimID: "usr_a", TS: hour.Add(-time.Hour), Up: 50, Down: 0},
		{Bucket: "hour", Dim: "user", DimID: "usr_b", TS: hour, Up: 10, Down: 500},
		{Bucket: "hour", Dim: "user", DimID: "usr_old", TS: hour.Add(-40 * time.Hour), Up: 9999, Down: 0},
		{Bucket: "day", Dim: "user", DimID: "usr_day", TS: hour, Up: 1 << 40},
		{Bucket: "hour", Dim: "node", DimID: "nod_a", TS: hour, Up: 1, Down: 1},
	} {
		if err := db.Create(&a).Error; err != nil {
			t.Fatal(err)
		}
	}
	type row struct {
		ID   string `json:"id"`
		Up   int64  `json:"up"`
		Down int64  `json:"down"`
	}
	var rows []row
	env.callJSON(t, tok, "mahiru_traffic_top", map[string]any{"dim": "user"}, &rows)
	if len(rows) != 2 || rows[0] != (row{"usr_b", 10, 500}) || rows[1] != (row{"usr_a", 150, 100}) {
		t.Fatalf("24h: %+v", rows)
	}
	rows = nil
	env.callJSON(t, tok, "mahiru_traffic_top", map[string]any{"dim": "user", "hours": 48}, &rows)
	if len(rows) != 3 || rows[0].ID != "usr_old" {
		t.Fatalf("48h: %+v", rows)
	}
	rows = nil
	env.callJSON(t, tok, "mahiru_traffic_top", map[string]any{"dim": "user", "hours": 100000}, &rows) // out of range: 24h
	if len(rows) != 2 {
		t.Fatalf("out of range hours: %+v", rows)
	}
	rows = nil
	env.callJSON(t, tok, "mahiru_traffic_top", map[string]any{"dim": "node", "hours": "12"}, &rows) // not a number: 24h
	if len(rows) != 1 || rows[0].ID != "nod_a" {
		t.Fatalf("node: %+v", rows)
	}
	if text, isErr := env.call(t, tok, "mahiru_traffic_top", map[string]any{"dim": "bogus"}); isErr || text != "null" {
		t.Fatalf("unknown dim: %q %v", text, isErr)
	}

	// every call is audited as the token
	var audits []model.AuditLog
	db.Where("action LIKE ?", "mcp.%").Order("created_at").Find(&audits)
	if len(audits) < 10 {
		t.Fatalf("%d audit rows", len(audits))
	}
	for _, a := range audits {
		if a.ActorKind != auth.KindAPIToken || a.ActorID != root.ID || a.ResourceType != "mcp" {
			t.Fatalf("audit %+v", a)
		}
	}
	var failed int64
	db.Model(&model.AuditLog{}).Where("action = ? AND result = ?", "mcp.mahiru_server_state", "failed").Count(&failed)
	if failed != 3 {
		t.Fatalf("failed calls audited: %d", failed)
	}
}

func TestWriteTools(t *testing.T) {
	env := newMCPEnv(t)
	root := env.admin(t, "root", "*")
	tok := env.token(t, root, true, append(readScopes, "servers:write", "nodes:write", "mcp:write")...)
	db := env.db
	srv := model.Server{Name: "s1"}
	db.Create(&srv)
	sid := srv.ID
	for _, name := range []string{"n1", "n2"} {
		db.Create(&model.Node{Name: name, Type: "vless", ServerID: &sid, Enabled: true})
	}

	// maintenance: a preview first
	var res map[string]any
	env.callJSON(t, tok, "mahiru_set_maintenance", map[string]any{"server_id": sid, "on": true}, &res)
	if res["preview"] != true || res["affected_nodes"] != float64(2) {
		t.Fatalf("preview %v", res)
	}
	maint := func() bool {
		var s model.Server
		db.Take(&s, "id = ?", sid)
		return s.Maintenance
	}
	if maint() {
		t.Fatal("a preview changes nothing")
	}
	env.callJSON(t, tok, "mahiru_set_maintenance", map[string]any{"server_id": sid, "on": true, "confirm": "yes"}, &res)
	if res["preview"] != true || maint() {
		t.Fatal("confirm must be the boolean true")
	}
	if text, isErr := env.call(t, tok, "mahiru_set_maintenance", map[string]any{"server_id": sid, "on": true, "confirm": true}); isErr || text != "null" || !maint() {
		t.Fatalf("on: %q %v", text, isErr)
	}
	env.call(t, tok, "mahiru_set_maintenance", map[string]any{"server_id": sid, "on": false, "confirm": true})
	if maint() {
		t.Fatal("off")
	}

	// resync compiles a new revision once, then reports no change
	env.callJSON(t, tok, "mahiru_resync_server", map[string]any{"server_id": sid}, &res)
	if res["revision"] != float64(1) || res["changed"] != true {
		t.Fatalf("resync %v", res)
	}
	env.callJSON(t, tok, "mahiru_resync_server", map[string]any{"server_id": sid}, &res)
	if res["revision"] != float64(1) || res["changed"] != false {
		t.Fatalf("resync again %v", res)
	}
	var revs int64
	db.Model(&model.ConfigRevision{}).Where("server_id = ?", sid).Count(&revs)
	if revs != 1 {
		t.Fatalf("%d revisions", revs)
	}
	if _, isErr := env.call(t, tok, "mahiru_resync_server", map[string]any{"server_id": "srv_missing"}); !isErr {
		t.Fatal("unknown server must fail")
	}

	// delete: a referenced node is only previewed, even with confirm
	target := model.Node{Name: "exit", Type: "vless", Enabled: true}
	db.Create(&target)
	tid := target.ID
	relay := model.Node{Name: "relay", Type: "vless", TargetNodeID: &tid, Enabled: true}
	db.Create(&relay)
	u := model.User{Username: "u1", Status: model.StatusActive}
	db.Create(&u)
	db.Create(&model.UserCredential{UserID: u.ID, NodeID: tid, Identity: "u." + u.ID + "." + tid})
	env.callJSON(t, tok, "mahiru_delete_node", map[string]any{"node_id": tid, "confirm": true}, &res)
	refs, _ := res["references"].([]any)
	if res["preview"] != true || len(refs) != 1 || res["users_with_credentials"] != float64(1) {
		t.Fatalf("referenced: %v", res)
	}
	exists := func(id string) bool {
		var n int64
		db.Model(&model.Node{}).Where("id = ?", id).Count(&n)
		return n == 1
	}
	if !exists(tid) {
		t.Fatal("a referenced node must stay")
	}
	// the relay itself is not referenced: preview, then delete
	env.callJSON(t, tok, "mahiru_delete_node", map[string]any{"node_id": relay.ID}, &res)
	if res["preview"] != true || !exists(relay.ID) {
		t.Fatalf("preview %v", res)
	}
	env.callJSON(t, tok, "mahiru_delete_node", map[string]any{"node_id": relay.ID, "confirm": true}, &res)
	if res["deleted"] != true || exists(relay.ID) {
		t.Fatalf("delete %v", res)
	}
	// now the exit is free; its credentials go with it
	env.callJSON(t, tok, "mahiru_delete_node", map[string]any{"node_id": tid, "confirm": true}, &res)
	var creds int64
	db.Model(&model.UserCredential{}).Where("node_id = ?", tid).Count(&creds)
	if res["deleted"] != true || exists(tid) || creds != 0 {
		t.Fatalf("delete exit %v, %d credentials left", res, creds)
	}

	var audits int64
	db.Model(&model.AuditLog{}).Where("action = ? AND actor_kind = ?", "mcp.mahiru_delete_node", auth.KindAPIToken).Count(&audits)
	if audits != 4 {
		t.Fatalf("%d delete audits", audits)
	}
}

func TestMCPBodyCapAndBusInvalidationAndMissingServer(t *testing.T) {
	env := newMCPEnv(t)
	root := env.admin(t, "root", "*")
	tok := env.token(t, root, true, append(readScopes, "servers:write", "nodes:write", "mcp:write")...)

	var gotEvents []string
	env.d.Bus.Handle("resource.", func(ev events.Event) {
		gotEvents = append(gotEvents, ev.Topic)
	})

	// 1. mahiru_set_maintenance on unknown server must return tool error
	if text, isErr := env.call(t, tok, "mahiru_set_maintenance", map[string]any{"server_id": "srv_nonexistent", "on": true, "confirm": true}); !isErr || !strings.Contains(text, "server not found") {
		t.Fatalf("expected server not found error, got isErr=%v text=%q", isErr, text)
	}

	// 2. mahiru_set_maintenance on real server publishes resource.servers
	srv := model.Server{Name: "s-bus"}
	env.db.Create(&srv)
	if text, isErr := env.call(t, tok, "mahiru_set_maintenance", map[string]any{"server_id": srv.ID, "on": true, "confirm": true}); isErr || text != "null" {
		t.Fatalf("set maintenance failed: %v %s", isErr, text)
	}

	// 3. mahiru_delete_node publishes resource.nodes
	nd := model.Node{Name: "n-bus", Type: "vless", Enabled: true}
	env.db.Create(&nd)
	var res map[string]any
	env.callJSON(t, tok, "mahiru_delete_node", map[string]any{"node_id": nd.ID, "confirm": true}, &res)
	if res["deleted"] != true {
		t.Fatalf("delete node failed: %v", res)
	}

	if len(gotEvents) != 2 || gotEvents[0] != "resource.servers" || gotEvents[1] != "resource.nodes" {
		t.Fatalf("expected [resource.servers resource.nodes], got %v", gotEvents)
	}

	// 4. Request body > 1 MiB is rejected cleanly by MaxBytesReader
	huge := `{"jsonrpc":"2.0","id":1,"method":"ping","pad":"` + strings.Repeat("a", (1<<20)+1024) + `"}`
	req, _ := http.NewRequest(http.MethodPost, env.srv.URL+"/mcp", strings.NewReader(huge))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var rr rpcResp
	if err := json.Unmarshal(body, &rr); err != nil || rr.Error == nil || rr.Error.Code != -32700 {
		t.Fatalf("expected parse error (-32700) on oversized MCP payload, got %s", string(body))
	}
}
