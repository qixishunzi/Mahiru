package auth

import (
	"sort"
	"strings"
)

// Resources that carry read/write permissions.
var Resources = []string{
	"dashboard", "servers", "cores", "inbounds", "outbounds", "nodes", "node_groups", "forwards", "chains",
	"routing", "user_exits", "lb_policies", "private_links", "wireguard", "users", "plans",
	"subscriptions", "sub_templates", "traffic", "dns", "domains", "certificates", "rule_sets", "nginx",
	"external", "speedtests", "alerts", "notifications", "tasks", "logs", "audit", "announcements",
	"admins", "roles", "api_tokens", "backups", "settings", "updates",
}

// SpecialPermissions are action permissions beyond read/write.
var SpecialPermissions = []string{
	"servers:exec_task",     // dispatch structured tasks to agents
	"certificates:read_key", // read TLS private keys
	"backups:restore",       // restore backups
	"users:credentials",     // view user proxy credentials / share links
	"mcp:write",             // write actions through MCP
	"traffic:monitor",       // view traffic monitoring and switch it on servers
}

// AllPermissions lists every permission string.
func AllPermissions() []string {
	out := make([]string, 0, len(Resources)*2+len(SpecialPermissions))
	for _, r := range Resources {
		out = append(out, r+":read", r+":write")
	}
	out = append(out, SpecialPermissions...)
	sort.Strings(out)
	return out
}

// BuiltinRole describes a built-in role.
type BuiltinRole struct {
	Name        string
	Description string
	Permissions []string
}

func rw(res ...string) []string {
	var out []string
	for _, r := range res {
		out = append(out, r+":read", r+":write")
	}
	return out
}

func ro(res ...string) []string {
	var out []string
	for _, r := range res {
		out = append(out, r+":read")
	}
	return out
}

// BuiltinRoles are seeded and kept up to date at startup.
func BuiltinRoles() []BuiltinRole {
	network := []string{"servers", "cores", "inbounds", "outbounds", "nodes", "node_groups", "forwards", "chains",
		"routing", "user_exits", "lb_policies", "private_links", "wireguard", "dns", "domains", "certificates",
		"rule_sets", "nginx", "external", "speedtests", "alerts", "tasks", "updates"}
	ops := append(rw(network...), ro("dashboard", "users", "plans", "subscriptions", "traffic", "logs", "audit", "notifications", "backups")...)
	ops = append(ops, "servers:exec_task", "notifications:write")
	userAdmin := append(rw("users", "plans", "subscriptions", "sub_templates", "announcements"),
		ro("dashboard", "nodes", "node_groups", "traffic", "servers", "user_exits", "audit")...)
	userAdmin = append(userAdmin, "users:credentials")
	var observer []string
	for _, r := range Resources {
		observer = append(observer, r+":read")
	}
	return []BuiltinRole{
		{Name: "super_admin", Description: "全部权限", Permissions: []string{"*"}},
		{Name: "ops_admin", Description: "网络资源与运维", Permissions: ops},
		{Name: "user_admin", Description: "用户、套餐与订阅", Permissions: userAdmin},
		{Name: "observer", Description: "只读（不含密钥）", Permissions: observer},
	}
}

// PermSet is a set of permissions with wildcard support.
type PermSet map[string]struct{}

// NewPermSet builds a set.
func NewPermSet(perms []string) PermSet {
	s := PermSet{}
	for _, p := range perms {
		s[strings.TrimSpace(p)] = struct{}{}
	}
	return s
}

// Has reports whether perm is granted. "x:write" implies "x:read";
// "*" grants everything; "x:*" grants all actions on x.
func (s PermSet) Has(perm string) bool {
	if _, ok := s["*"]; ok {
		return true
	}
	if _, ok := s[perm]; ok {
		return true
	}
	res, act, ok := strings.Cut(perm, ":")
	if !ok {
		return false
	}
	if _, ok := s[res+":*"]; ok {
		return true
	}
	if act == "read" {
		if _, ok := s[res+":write"]; ok {
			return true
		}
	}
	return false
}

// List returns the sorted permissions.
func (s PermSet) List() []string {
	out := make([]string, 0, len(s))
	for p := range s {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Intersect returns permissions present in both (used for API token scopes).
func (s PermSet) Intersect(scopes []string) PermSet {
	out := PermSet{}
	for _, p := range scopes {
		if s.Has(p) {
			out[p] = struct{}{}
		} else if strings.HasSuffix(p, ":*") {
			res := strings.TrimSuffix(p, ":*")
			for _, a := range []string{"read", "write"} {
				if s.Has(res + ":" + a) {
					out[res+":"+a] = struct{}{}
				}
			}
		}
	}
	return out
}
