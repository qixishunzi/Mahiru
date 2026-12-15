package format

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/dlclark/regexp2"
	"gopkg.in/yaml.v3"
)

// Config file templates: a complete client configuration (Mihomo YAML,
// sing-box JSON, Surge / Loon / Quantumult X profiles) into which the panel
// writes the subscription's nodes. Groups pick their nodes with the usual
// community syntax:
//
//   - Mihomo: include-all / include-all-proxies / include-all-providers,
//     filter / exclude-filter (regular expressions, `-separated alternatives,
//     or the name of a top level string variable), include-type /
//     exclude-type, the placeholders __PROXY_NODES__ / __PROXY_PROVIDERS__ in
//     proxies, and dialer-proxy-group (chain the group's nodes through
//     another group). These keys are resolved here, so the result also works
//     in clients without them (Clash, Stash).
//   - sing-box: "{all}" in a group's outbounds plus an optional
//     "filter": [{"action": "include"|"exclude", "keywords": ["regex"]}].
//   - Surge / Loon / Quantumult X: the nodes replace the proxy section
//     ([Proxy] / [server_local]); groups use the client's own filters
//     (policy-regex-filter, server-tag-regex, …).
//
// Groups left without members are removed (and references to them), unless a
// rule still uses them: those fall back to DIRECT.

// File template formats.
const (
	FileClash   = "clash"
	FileSingBox = "singbox"
	FileSurge   = "surge"
	FileLoon    = "loon"
	FileQuanX   = "quanx"
)

// FileFormats lists the template formats.
var FileFormats = []string{FileClash, FileSingBox, FileSurge, FileLoon, FileQuanX}

// MaxFileTemplate is the largest accepted template (bytes).
const MaxFileTemplate = 512 << 10

// FileFormatOf is the template format a client reads ("" when the client
// only takes node lists).
func FileFormatOf(clientID string) string {
	c, ok := LookupClient(clientID)
	if !ok {
		return ""
	}
	switch c.Generator {
	case genMihomo, genClash, genStash:
		return FileClash
	case genSingBox:
		return FileSingBox
	case genSurge:
		return FileSurge
	case genLoon:
		return FileLoon
	case genQuanX:
		return FileQuanX
	}
	return ""
}

// DetectFileFormat guesses the format of a template ("" when unknown).
func DetectFileFormat(content []byte) string {
	t := bytes.TrimSpace(bytes.TrimPrefix(content, []byte("\xef\xbb\xbf")))
	if len(t) == 0 {
		return ""
	}
	if t[0] == '{' {
		return FileSingBox
	}
	low := strings.ToLower(string(t))
	switch {
	case strings.Contains(low, "[server_local]") || strings.Contains(low, "[filter_remote]") || strings.Contains(low, "[policy]"):
		return FileQuanX
	case strings.Contains(low, "[remote filter]") || strings.Contains(low, "[remote proxy]") || strings.Contains(low, "[proxy chain]"):
		return FileLoon
	case strings.Contains(low, "[proxy group]") || strings.Contains(low, "[general]"):
		return FileSurge
	}
	var probe map[string]any
	if yaml.Unmarshal(t, &probe) == nil && probe != nil {
		return FileClash
	}
	return ""
}

// ValidateFile checks that a template is a well formed document of its format.
func ValidateFile(fileFormat string, content []byte) error {
	if len(content) > MaxFileTemplate {
		return fmt.Errorf("the template is larger than %d KB", MaxFileTemplate>>10)
	}
	if len(bytes.TrimSpace(content)) == 0 {
		return errors.New("the template is empty")
	}
	switch fileFormat {
	case FileClash:
		doc, err := parseFileYAML(content)
		if err != nil {
			return err
		}
		if v, ok := doc.get("proxy-groups"); ok && v != nil {
			if _, ok := v.([]any); !ok {
				return errors.New("proxy-groups is not a list")
			}
		}
		return nil
	case FileSingBox:
		_, err := parseFileJSON(content)
		return err
	case FileSurge, FileLoon, FileQuanX:
		for _, l := range strings.Split(string(content), "\n") {
			if confSection(l) != "" {
				return nil
			}
		}
		return errors.New("no [section] found: not a profile of this client")
	}
	return fmt.Errorf("unknown template format %q", fileFormat)
}

// GenerateFile renders a config file template for clientID with the nodes.
func GenerateFile(clientID string, content []byte, nodes []Node, opt Options) (*Output, error) {
	c, ok := LookupClient(clientID)
	if !ok {
		return nil, fmt.Errorf("unknown subscription client %q", clientID)
	}
	ff := FileFormatOf(clientID)
	if ff == "" {
		return nil, fmt.Errorf("%s does not use config file templates", c.Name)
	}
	if err := ValidateFile(ff, content); err != nil {
		return nil, err
	}
	opt.Groups, opt.Rules, opt.RuleProviders, opt.DNS, opt.Override = nil, nil, nil, nil, nil
	g := newGen(c, nodes, opt)
	g.fl = &fileLimits{deadline: time.Now().Add(fileRenderBudget), cache: map[string]*matcher{}}
	var (
		body []byte
		err  error
	)
	switch ff {
	case FileClash:
		body, err = g.clashFile(content)
	case FileSingBox:
		body, err = g.singBoxFile(content)
	case FileSurge:
		body = g.confFile(content, "proxy", g.surgeProxy, nil)
	case FileLoon:
		body = g.confFile(content, "proxy", g.loonProxy, nil)
	case FileQuanX:
		body = g.confFile(content, "server_local", g.quanXProxy, quanXSections)
	}
	if err == nil {
		err = g.fl.err
	}
	if err == nil && len(body) > maxFileOutput {
		err = fmt.Errorf("the generated profile is larger than %d MB", maxFileOutput>>20)
	}
	if err != nil {
		return nil, err
	}
	out := &Output{ContentType: contentType(c.Format), Body: body, Filtered: g.filtered, Warnings: g.warnings}
	out.Headers = g.headers()
	return out, nil
}

// Limits of one config file template render: templates come from users too,
// so patterns, time and size are bounded.
const (
	fileRenderBudget = 2 * time.Second
	maxFilePatterns  = 256      // distinct filter patterns
	maxFileRE2       = 32       // of them needing the backtracking engine
	maxFileOutput    = 16 << 20 // bytes
	maxFileExpanded  = 4 << 20  // bytes of YAML scalars after aliases
)

type fileLimits struct {
	deadline time.Time
	cache    map[string]*matcher
	re2      int
	err      error
}

var errFileTooSlow = errors.New("the template takes too long to apply (simplify its filters)")

// expired records and reports that the render ran out of time.
func (g *gen) expired() bool {
	if g.fl == nil {
		return false
	}
	if g.fl.err == nil && time.Now().After(g.fl.deadline) {
		g.fl.err = errFileTooSlow
	}
	return g.fl.err != nil
}

// ---------------------------------------------------------------------------
// Node matching
// ---------------------------------------------------------------------------

// matcher is a node name pattern: Go syntax, or .NET / Mihomo syntax
// (look-arounds) with a time limit.
type matcher struct {
	re  *regexp.Regexp
	re2 *regexp2.Regexp
}

func compileMatcher(expr string) (*matcher, error) {
	if re, err := regexp.Compile(expr); err == nil {
		return &matcher{re: re}, nil
	}
	re2, err := regexp2.Compile(expr, regexp2.RE2)
	if err != nil {
		if re2, err = regexp2.Compile(expr, 0); err != nil {
			return nil, err
		}
	}
	re2.MatchTimeout = 20 * time.Millisecond
	return &matcher{re2: re2}, nil
}

func (m *matcher) match(s string) bool {
	if m.re != nil {
		return m.re.MatchString(s)
	}
	ok, err := m.re2.MatchString(s)
	return err == nil && ok
}

// patterns compiles a Mihomo filter: alternatives separated by backticks.
// Each distinct pattern is compiled once per render, within the limits.
func (g *gen) patterns(expr, where string) []*matcher {
	var out []*matcher
	for _, p := range strings.Split(expr, "`") {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if g.fl != nil {
			if m, ok := g.fl.cache[p]; ok {
				if m != nil {
					out = append(out, m)
				}
				continue
			}
			if len(g.fl.cache) >= maxFilePatterns {
				if g.fl.err == nil {
					g.fl.err = fmt.Errorf("the template has more than %d filter patterns", maxFilePatterns)
				}
				return nil
			}
		}
		m, err := compileMatcher(p)
		if err == nil && m.re2 != nil && g.fl != nil {
			if g.fl.re2++; g.fl.re2 > maxFileRE2 {
				if g.fl.err == nil {
					g.fl.err = fmt.Errorf("the template has more than %d look-around patterns", maxFileRE2)
				}
				return nil
			}
		}
		if g.fl != nil {
			g.fl.cache[p] = m // nil: invalid, warned once
		}
		if err != nil {
			g.warnf("%s: invalid pattern %q ignored", where, p)
			continue
		}
		out = append(out, m)
	}
	return out
}

// anyMatch reports whether a pattern matches; false once the render is out
// of time.
func (g *gen) anyMatch(ms []*matcher, s string) bool {
	for _, m := range ms {
		if g.expired() {
			return false
		}
		if m.match(s) {
			return true
		}
	}
	return false
}

// typeSet parses "vless|vmess" (Mihomo / common protocol names).
func typeSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, t := range strings.FieldsFunc(s, func(r rune) bool { return r == '|' || r == ',' || r == ' ' }) {
		out[normProto(t)] = true
		if strings.EqualFold(t, "hysteria") {
			out["hysteria2"] = true // the only Hysteria the panel serves
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Mihomo / Clash / Stash
// ---------------------------------------------------------------------------

// clashKeys are the top level keys of a Mihomo profile; other top level
// strings may serve as filter variables.
var clashKeys = map[string]bool{
	"port": true, "socks-port": true, "redir-port": true, "tproxy-port": true, "mixed-port": true, "allow-lan": true,
	"bind-address": true, "lan-allowed-ips": true, "lan-disallowed-ips": true, "authentication": true, "skip-auth-prefixes": true,
	"mode": true, "log-level": true, "ipv6": true, "external-controller": true, "external-controller-tls": true,
	"external-controller-unix": true, "external-controller-pipe": true, "external-controller-cors": true, "external-doh-server": true,
	"external-ui": true, "external-ui-name": true, "external-ui-url": true, "secret": true, "interface-name": true, "routing-mark": true,
	"unified-delay": true, "tcp-concurrent": true, "find-process-mode": true, "global-client-fingerprint": true,
	"keep-alive-interval": true, "keep-alive-idle": true, "disable-keep-alive": true, "geodata-mode": true, "geodata-loader": true,
	"geo-auto-update": true, "geo-update-interval": true, "geox-url": true, "geosite-matcher": true, "global-ua": true,
	"etag-support": true, "profile": true, "sniffer": true, "tun": true, "dns": true, "hosts": true, "proxies": true,
	"proxy-groups": true, "proxy-providers": true, "rule-providers": true, "rules": true, "sub-rules": true, "listeners": true,
	"tunnels": true, "experimental": true, "ntp": true, "tls": true, "iptables": true, "ebpf": true, "clash-for-android": true,
}

// clashBuiltin are Mihomo's built-in policies (GLOBAL may also be defined
// by the profile, as the group used in global mode).
var clashBuiltin = map[string]bool{"DIRECT": true, "REJECT": true, "REJECT-DROP": true, "PASS": true, "COMPATIBLE": true}

func (g *gen) clashFile(src []byte) ([]byte, error) {
	doc, err := parseFileYAML(src)
	if err != nil {
		return nil, err
	}
	// top level strings used as filter variables are removed from the result
	usedVars := map[string]bool{}
	resolve := func(v string) string {
		v = strings.TrimSpace(v)
		if v == "" || clashKeys[v] {
			return v
		}
		if raw, ok := doc.get(v); ok {
			if s, ok := yamlString(raw); ok {
				usedVars[v] = true
				return s
			}
		}
		return v
	}

	// the template's own proxies stay (in front of the nodes)
	var own []*omap
	known := map[string]bool{}
	for k := range clashBuiltin {
		known[k] = true
	}
	if raw, _ := doc.get("proxies"); raw != nil {
		list, _ := raw.([]any)
		for _, p := range list {
			if m, ok := p.(*omap); ok {
				if name, _ := yamlString(mget(m, "name")); name != "" && !known[name] {
					known[name] = true
					own = append(own, m)
				}
			}
		}
	}
	var nodes []*gnode
	for _, n := range g.nodes {
		if known[n.final] {
			g.warnf("node %q left out: the template defines a proxy with that name", n.final)
			continue
		}
		known[n.final] = true
		nodes = append(nodes, n)
	}
	var providers []string
	if raw, ok := doc.get("proxy-providers"); ok {
		if m, ok := raw.(*omap); ok {
			for _, e := range m.kvs {
				providers = append(providers, e.k)
			}
		}
	}

	type grp struct {
		m       *omap
		name    string
		proxies []string
		use     []string
	}
	var groups []*grp
	rawGroups, _ := doc.get("proxy-groups")
	glist, _ := rawGroups.([]any)
	for _, e := range glist {
		m, ok := e.(*omap)
		if !ok {
			continue
		}
		name, _ := yamlString(mget(m, "name"))
		if name == "" || known[name] {
			g.warnf("proxy group %q left out: empty or duplicate name", name)
			continue
		}
		known[name] = true
		groups = append(groups, &grp{m: m, name: name})
	}
	known["GLOBAL"] = true         // built in when the profile does not define it
	dialers := map[string]string{} // node → group it is dialed through
	for _, gr := range groups {
		m := gr.m
		incAll, _ := yamlBool(mget(m, "include-all"))
		incProxies, _ := yamlBool(mget(m, "include-all-proxies"))
		incProviders, _ := yamlBool(mget(m, "include-all-providers"))
		filter, _ := yamlString(mget(m, "filter"))
		exclude, _ := yamlString(mget(m, "exclude-filter"))
		incType, _ := yamlString(mget(m, "include-type"))
		excType, _ := yamlString(mget(m, "exclude-type"))
		filter, exclude = resolve(filter), resolve(exclude)
		listed := yamlStrings(mget(m, "proxies"))
		placeholder := false
		for _, p := range listed {
			if p == "__PROXY_NODES__" {
				placeholder = true
			}
		}
		wantNodes := incAll || incProxies || placeholder || filter != "" || exclude != "" || incType != ""
		var matched []string
		if wantNodes {
			in, out := g.patterns(filter, "group "+gr.name), g.patterns(exclude, "group "+gr.name)
			inT, outT := typeSet(incType), typeSet(excType)
			for _, n := range nodes {
				if len(in) > 0 && !g.anyMatch(in, n.final) {
					continue
				}
				if len(out) > 0 && g.anyMatch(out, n.final) {
					continue
				}
				if len(inT) > 0 && !inT[n.proto] {
					continue
				}
				if outT[n.proto] {
					continue
				}
				matched = append(matched, n.final)
			}
		}
		seen := map[string]bool{}
		add := func(s string) {
			if !seen[s] && s != gr.name {
				seen[s] = true
				gr.proxies = append(gr.proxies, s)
			}
		}
		wantProviders := incAll || incProviders
		for _, p := range listed {
			switch {
			case p == "__PROXY_NODES__":
				for _, n := range matched {
					add(n)
				}
			case p == "__PROXY_PROVIDERS__":
				wantProviders = true
			case known[p]:
				add(p)
			default:
				g.warnf("proxy group %q: unknown member %q dropped", gr.name, p)
			}
		}
		if !placeholder {
			for _, n := range matched {
				add(n)
			}
		}
		for _, u := range yamlStrings(mget(m, "use")) {
			if contains(providers, u) && !contains(gr.use, u) {
				gr.use = append(gr.use, u)
			}
		}
		if wantProviders {
			for _, p := range providers {
				if !contains(gr.use, p) {
					gr.use = append(gr.use, p)
				}
			}
		}
		if d, _ := yamlString(mget(m, "dialer-proxy-group")); d != "" {
			if g.c.Chain != "dialer-proxy" {
				g.warnf("proxy group %q: chaining through %q is not supported by %s", gr.name, d, g.c.Name)
			} else {
				for _, n := range matched {
					if _, ok := dialers[n]; !ok {
						dialers[n] = d
					}
				}
			}
		}
		for _, k := range []string{"include-all", "include-all-proxies", "include-all-providers", "include-type", "dialer-proxy-group"} {
			m.del(k)
		}
		// Mihomo applies filter / exclude-* to provider proxies itself
		if g.c.Generator == genMihomo && len(gr.use) > 0 {
			if filter != "" {
				m.set("filter", filter)
			}
			if exclude != "" {
				m.set("exclude-filter", exclude)
			}
		} else {
			m.del("filter")
			m.del("exclude-filter")
			m.del("exclude-type")
		}
	}

	// rules and dialers keep the groups they name; other groups without
	// members go away
	referenced := map[string]bool{}
	for _, key := range []string{"rules", "sub-rules", "dns"} {
		raw, _ := doc.get(key)
		collectRuleRefs(raw, referenced)
	}
	for _, d := range dialers {
		referenced[d] = true
	}
	for _, p := range own {
		if d, _ := yamlString(mget(p, "dialer-proxy")); d != "" {
			referenced[d] = true
		}
	}
	alive := map[string]bool{}
	degraded := map[string]bool{}
	for _, gr := range groups {
		alive[gr.name] = true
	}
	for changed := true; changed; {
		changed = false
		for _, gr := range groups {
			if !alive[gr.name] || len(gr.proxies) > 0 || len(gr.use) > 0 {
				continue
			}
			if referenced[gr.name] {
				// Keep the group as DIRECT only so rules targeting it stay valid,
				// and drop it from outer groups so Manual / Global / Final never
				// pick a degraded empty region group as their default.
				gr.proxies = []string{"DIRECT"}
				if !degraded[gr.name] {
					degraded[gr.name] = true
					changed = true
					for _, o := range groups {
						if o.name != gr.name {
							o.proxies = without(o.proxies, gr.name)
						}
					}
				}
				continue
			}
			alive[gr.name] = false
			changed = true
			for _, o := range groups {
				o.proxies = without(o.proxies, gr.name)
			}
		}
	}
	var outGroups []any
	for _, gr := range groups {
		if !alive[gr.name] {
			continue
		}
		if len(gr.proxies) > 0 {
			gr.m.set("proxies", gr.proxies)
		} else {
			gr.m.del("proxies")
		}
		if len(gr.use) > 0 {
			gr.m.set("use", gr.use)
		} else {
			gr.m.del("use")
		}
		outGroups = append(outGroups, gr.m)
	}
	for name, d := range dialers {
		if !alive[d] {
			delete(dialers, name)
		}
	}

	proxies := make([]any, 0, len(own)+len(nodes))
	for _, p := range own {
		proxies = append(proxies, p)
	}
	for _, n := range nodes {
		p := g.clashProxy(n)
		if d := dialers[n.final]; d != "" {
			if _, set := p.get("dialer-proxy"); !set {
				p.set("dialer-proxy", d)
			}
		}
		proxies = append(proxies, p)
	}
	if _, ok := doc.get("proxies"); ok {
		doc.set("proxies", proxies)
	} else {
		doc.insertBefore("proxy-groups", "proxies", proxies) // where people expect it
	}
	if _, ok := doc.get("proxy-groups"); ok || len(outGroups) > 0 {
		doc.set("proxy-groups", outGroups)
	}
	for v := range usedVars {
		doc.del(v)
	}
	g.dropUnknownRules(doc, known, alive)
	body, err := encodeYAML(doc)
	if err != nil {
		return nil, fmt.Errorf("encode YAML: %w", err)
	}
	if err := validateClashYAML(body); err != nil {
		return nil, fmt.Errorf("the template does not produce a valid %s profile: %w", g.c.Name, err)
	}
	return body, nil
}

// dropUnknownRules removes simple rules whose target no longer exists.
func (g *gen) dropUnknownRules(doc *omap, known, alive map[string]bool) {
	raw, ok := doc.get("rules")
	if !ok {
		return
	}
	list, _ := raw.([]any)
	var keep []any
	for _, r := range list {
		line, ok := yamlString(r)
		if !ok {
			keep = append(keep, r)
			continue
		}
		if strings.Contains(line, "(") {
			keep = append(keep, r)
			continue
		}
		parts := strings.Split(line, ",")
		target := ""
		if strings.EqualFold(strings.TrimSpace(parts[0]), "MATCH") && len(parts) >= 2 {
			target = strings.TrimSpace(parts[1])
		} else if len(parts) >= 3 {
			target = strings.TrimSpace(parts[2])
		}
		if target != "" && !clashBuiltin[target] && (!known[target] || isGroupName(target, alive) && !alive[target]) {
			g.warnf("rule %q dropped: unknown policy %q", line, target)
			continue
		}
		keep = append(keep, r)
	}
	doc.set("rules", keep)
}

func isGroupName(name string, alive map[string]bool) bool {
	_, ok := alive[name]
	return ok
}

func collectRuleRefs(raw any, into map[string]bool) {
	switch t := raw.(type) {
	case []any:
		for _, r := range t {
			collectRuleRefs(r, into)
		}
	case *omap:
		for _, e := range t.kvs {
			collectRuleRefs(e.v, into)
		}
	default:
		if s, ok := yamlString(t); ok {
			for _, p := range strings.Split(s, ",") {
				p = strings.Trim(strings.TrimSpace(p), "()")
				into[p] = true
				if _, via, ok := strings.Cut(p, "#"); ok { // DNS server through a group
					into[via] = true
				}
			}
		}
	}
}

func without(list []string, s string) []string {
	out := list[:0]
	for _, v := range list {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}

func mget(m *omap, k string) any {
	v, _ := m.get(k)
	return v
}

func yamlString(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case *yaml.Node:
		if t.Kind == yaml.ScalarNode {
			return t.Value, true
		}
	}
	return "", false
}

func yamlBool(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case *yaml.Node:
		if t.Kind == yaml.ScalarNode {
			switch strings.ToLower(t.Value) {
			case "true", "yes", "on":
				return true, true
			case "false", "no", "off":
				return false, true
			}
		}
	}
	return false, false
}

func yamlStrings(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, e := range list {
		if s, ok := yamlString(e); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// parseFileYAML reads a Mihomo profile: anchors, aliases and merge keys are
// resolved (with a budget against alias bombs); top level keys that only
// carry an anchor are dropped.
func parseFileYAML(src []byte) (*omap, error) {
	var n yaml.Node
	if err := yaml.Unmarshal(src, &n); err != nil {
		return nil, fmt.Errorf("not valid YAML: %w", err)
	}
	budget := yamlBudget{nodes: 200_000, bytes: maxFileExpanded}
	v, err := yamlValue(&n, &budget, 0)
	if err != nil {
		return nil, err
	}
	m, ok := v.(*omap)
	if !ok {
		return nil, errors.New("the template must be a YAML mapping")
	}
	// `name: &anchor {...}` blocks that are not profile keys exist only to
	// be merged elsewhere
	if len(n.Content) > 0 && n.Content[0].Kind == yaml.MappingNode {
		top := n.Content[0]
		for i := 0; i+1 < len(top.Content); i += 2 {
			k, val := top.Content[i], top.Content[i+1]
			if val.Anchor != "" && !clashKeys[k.Value] && val.Kind != yaml.ScalarNode {
				m.del(k.Value)
			}
		}
	}
	return m, nil
}

// yamlBudget bounds what a YAML document expands to: aliases repeat whole
// subtrees, so both the nodes and the scalar bytes are counted.
type yamlBudget struct{ nodes, bytes int }

func yamlValue(n *yaml.Node, budget *yamlBudget, depth int) (any, error) {
	budget.nodes--
	budget.bytes -= len(n.Value)
	if budget.nodes < 0 || budget.bytes < 0 {
		return nil, errors.New("the template is too large (too many YAML nodes or aliases)")
	}
	if depth > 64 {
		return nil, errors.New("the template is nested too deeply")
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return yamlValue(n.Content[0], budget, depth+1)
	case yaml.AliasNode:
		if n.Alias == nil {
			return nil, errors.New("dangling YAML alias")
		}
		return yamlValue(n.Alias, budget, depth+1)
	case yaml.MappingNode:
		m := newMap()
		var merges []*omap
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("line %d: only scalar keys are supported", k.Line)
			}
			if budget.bytes -= len(k.Value); budget.bytes < 0 {
				return nil, errors.New("the template is too large (too many YAML nodes or aliases)")
			}
			v, err := yamlValue(n.Content[i+1], budget, depth+1)
			if err != nil {
				return nil, err
			}
			if k.Value == "<<" && k.Tag != "!!str" {
				switch t := v.(type) {
				case *omap:
					merges = append(merges, t)
				case []any:
					for _, e := range t {
						if mm, ok := e.(*omap); ok {
							merges = append(merges, mm)
						}
					}
				}
				continue
			}
			m.set(k.Value, v)
		}
		for _, mm := range merges {
			for _, e := range mm.kvs {
				if _, ok := m.get(e.k); !ok {
					m.set(e.k, e.v)
				}
			}
		}
		return m, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := yamlValue(c, budget, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.ScalarNode:
		if n.ShortTag() == "!!null" {
			return nil, nil
		}
		c := *n
		c.Anchor = ""
		return &c, nil
	}
	return nil, fmt.Errorf("unsupported YAML node kind %d", n.Kind)
}

// ---------------------------------------------------------------------------
// sing-box
// ---------------------------------------------------------------------------

func parseFileJSON(src []byte) (*omap, error) {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))))
	dec.UseNumber()
	v, err := decodeJSONOrdered(dec)
	if err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("not valid JSON: trailing data")
	}
	m, ok := v.(*omap)
	if !ok {
		return nil, errors.New("the template must be a JSON object")
	}
	return m, nil
}

var sbGroupTypes = map[string]bool{"selector": true, "urltest": true}

func (g *gen) singBoxFile(src []byte) ([]byte, error) {
	doc, err := parseFileJSON(src)
	if err != nil {
		return nil, err
	}
	var outbounds []*omap
	tags := map[string]bool{}
	for _, key := range []string{"outbounds", "endpoints"} {
		raw, _ := doc.get(key)
		list, _ := raw.([]any)
		for _, e := range list {
			if m, ok := e.(*omap); ok {
				if tag, _ := mget(m, "tag").(string); tag != "" {
					tags[tag] = true
				}
				if key == "outbounds" {
					outbounds = append(outbounds, m)
				}
			}
		}
	}
	used := map[string]bool{}
	for t := range tags {
		used[t] = true
	}
	var nodeOut, nodeEnd []any
	var names []*gnode
	for _, n := range g.nodes {
		if tags[n.final] {
			g.warnf("node %q left out: the template has an outbound with that tag", n.final)
			continue
		}
		used[n.final] = true
		names = append(names, n)
	}
	for _, n := range names {
		if n.proto == "wireguard" {
			nodeEnd = append(nodeEnd, g.sbWireGuard(n))
		} else {
			main, extra := g.sbOutbound(n, used)
			nodeOut = append(nodeOut, main)
			if extra != nil {
				nodeOut = append(nodeOut, extra)
				if t, _ := mget(extra, "tag").(string); t != "" {
					tags[t] = true
				}
			}
		}
		tags[n.final] = true
	}
	direct := ""
	for _, m := range outbounds {
		if t, _ := mget(m, "type").(string); t == "direct" {
			direct, _ = mget(m, "tag").(string)
			break
		}
	}
	needDirect := false
	for _, m := range outbounds {
		typ, _ := mget(m, "type").(string)
		if !sbGroupTypes[typ] {
			continue
		}
		tag, _ := mget(m, "tag").(string)
		var steps []struct {
			include bool
			ms      []*matcher
		}
		if raw, ok := m.get("filter"); ok {
			list, _ := raw.([]any)
			for _, f := range list {
				fm, ok := f.(*omap)
				if !ok {
					continue
				}
				action, _ := mget(fm, "action").(string)
				var ms []*matcher
				kw, _ := mget(fm, "keywords").([]any)
				for _, k := range kw {
					if s, ok := k.(string); ok {
						ms = append(ms, g.patterns(s, "group "+tag)...)
					}
				}
				steps = append(steps, struct {
					include bool
					ms      []*matcher
				}{action != "exclude", ms})
			}
			m.del("filter")
		}
		var members []string
		seen := map[string]bool{}
		add := func(s string) {
			if !seen[s] && s != tag {
				seen[s] = true
				members = append(members, s)
			}
		}
		raw, _ := m.get("outbounds")
		list, _ := raw.([]any)
		for _, e := range list {
			s, _ := e.(string)
			if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
				for _, n := range names {
					ok := true
					for _, st := range steps {
						if len(st.ms) == 0 {
							continue
						}
						if g.anyMatch(st.ms, n.final) != st.include {
							ok = false
							break
						}
					}
					if ok {
						add(n.final)
					}
				}
				continue
			}
			if tags[s] {
				add(s)
			} else if s != "" {
				g.warnf("group %q: unknown outbound %q dropped", tag, s)
			}
		}
		if len(members) == 0 {
			needDirect = true
			if direct == "" {
				direct = "direct"
				for i := 2; tags[direct]; i++ {
					direct = fmt.Sprintf("direct-%d", i)
				}
			}
			members = []string{direct}
		}
		m.set("outbounds", members)
		if d, _ := mget(m, "default").(string); d != "" && !contains(members, d) {
			m.del("default")
		}
	}
	all := make([]any, 0, len(outbounds)+len(nodeOut)+1)
	for _, m := range outbounds {
		all = append(all, m)
	}
	all = append(all, nodeOut...)
	if needDirect && !tags[direct] {
		all = append(all, newMap().set("type", "direct").set("tag", direct))
		tags[direct] = true
	}
	doc.set("outbounds", all)
	if len(nodeEnd) > 0 {
		raw, _ := doc.get("endpoints")
		list, _ := raw.([]any)
		doc.set("endpoints", append(list, nodeEnd...))
	}
	g.sbDropDangling(doc, tags)
	body, err := encodeJSON(doc)
	if err != nil {
		return nil, fmt.Errorf("encode JSON: %w", err)
	}
	if err := validateSingBox(body); err != nil {
		return nil, fmt.Errorf("the template does not produce a valid sing-box profile: %w", err)
	}
	return body, nil
}

// sbDropDangling removes references to outbounds that do not exist.
func (g *gen) sbDropDangling(doc *omap, tags map[string]bool) {
	if route, ok := mget(doc, "route").(*omap); ok {
		if f, _ := mget(route, "final").(string); f != "" && !tags[f] {
			g.warnf("route.final %q dropped: no such outbound", f)
			route.del("final")
		}
		if list, ok := mget(route, "rules").([]any); ok {
			var keep []any
			for _, r := range list {
				if rm, ok := r.(*omap); ok {
					if o, _ := mget(rm, "outbound").(string); o != "" && !tags[o] {
						g.warnf("route rule to %q dropped: no such outbound", o)
						continue
					}
				}
				keep = append(keep, r)
			}
			route.set("rules", keep)
		}
		if list, ok := mget(route, "rule_set").([]any); ok {
			for _, r := range list {
				if rm, ok := r.(*omap); ok {
					if o, _ := mget(rm, "download_detour").(string); o != "" && !tags[o] {
						rm.del("download_detour")
					}
				}
			}
		}
	}
	if dns, ok := mget(doc, "dns").(*omap); ok {
		if list, ok := mget(dns, "servers").([]any); ok {
			for _, s := range list {
				if sm, ok := s.(*omap); ok {
					if o, _ := mget(sm, "detour").(string); o != "" && !tags[o] {
						sm.del("detour")
					}
				}
			}
		}
	}
	raw, _ := doc.get("outbounds")
	list, _ := raw.([]any)
	for _, o := range list {
		if om, ok := o.(*omap); ok {
			if d, _ := mget(om, "detour").(string); d != "" && !tags[d] {
				om.del("detour")
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Surge / Loon / Quantumult X
// ---------------------------------------------------------------------------

// quanXSections must all be present for Quantumult X to load a profile.
var quanXSections = []string{"general", "dns", "policy", "server_remote", "filter_remote", "rewrite_remote",
	"server_local", "filter_local", "rewrite_local", "task_local", "http_backend", "mitm"}

// confSection returns the lower case name of a "[Section]" line ("" if not one).
func confSection(line string) string {
	t := strings.TrimSpace(line)
	if len(t) > 2 && t[0] == '[' && t[len(t)-1] == ']' {
		return strings.ToLower(strings.TrimSpace(t[1 : len(t)-1]))
	}
	return ""
}

func confComment(line string) bool {
	t := strings.TrimSpace(line)
	return t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") || strings.HasPrefix(t, "//")
}

// confBuiltinProxy reports lines like "DIRECT = direct" that a [Proxy]
// section may keep.
func confBuiltinProxy(line string) bool {
	_, v, ok := strings.Cut(line, "=")
	if !ok {
		return false
	}
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "direct" || strings.HasPrefix(v, "reject")
}

// confFile writes the nodes into the proxy section of a line based profile:
// node lines already there are replaced, comments and built-in policies stay.
func (g *gen) confFile(src []byte, section string, line func(*gnode) string, required []string) []byte {
	text := strings.ReplaceAll(strings.TrimPrefix(string(src), "\xef\xbb\xbf"), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	var nodeLines []string
	for _, n := range g.nodes {
		nodeLines = append(nodeLines, line(n))
	}
	var out []string
	found := false
	in := false
	have := map[string]bool{}
	for _, l := range lines {
		if s := confSection(l); s != "" {
			if in {
				out = append(out, nodeLines...)
				out = append(out, "")
			}
			have[s] = true
			in = s == section
			if in {
				found = true
			}
			out = append(out, l)
			continue
		}
		if in && !confComment(l) && !confBuiltinProxy(l) {
			continue
		}
		if g.c.Generator == genSurge && strings.HasPrefix(strings.TrimSpace(l), "#!MANAGED-CONFIG") {
			continue
		}
		out = append(out, l)
	}
	if in {
		out = append(out, nodeLines...)
	}
	if !found {
		// a profile without the section gets it in front of the groups
		block := append([]string{"[" + confSectionTitle(g.c.Generator, section) + "]"}, nodeLines...)
		block = append(block, "")
		at := len(out)
		for i, l := range out {
			if s := confSection(l); s == "proxy group" || s == "remote proxy" || s == "remote filter" || s == "policy" {
				at = i
				break
			}
		}
		if at == len(out) {
			block = append([]string{""}, block...)
		}
		out = append(out[:at], append(block, out[at:]...)...)
		have[section] = true
	}
	for _, s := range required {
		if !have[s] {
			out = append(out, "", "["+s+"]")
		}
	}
	body := strings.Join(out, "\n")
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if g.c.Generator == genSurge {
		if u := strings.TrimSpace(g.opt.ManagedURL); isHTTPURL(u) {
			body = fmt.Sprintf("#!MANAGED-CONFIG %s interval=%d strict=false\n", u, managedInterval(g.opt.UpdateIntervalHours)) + body
		}
	}
	return []byte(body)
}

func confSectionTitle(gen, section string) string {
	if gen == genQuanX {
		return section
	}
	return strings.ToUpper(section[:1]) + section[1:]
}
