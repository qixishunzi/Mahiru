package format

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

const (
	defaultTestURL  = "https://www.gstatic.com/generate_204"
	defaultInterval = 300
	defaultGroupSel = "🚀 节点选择"
	defaultGroupURL = "♻️ 自动选择"
	maxWarnHeader   = 20
)

// gnode is an included node with its final (deduplicated) name.
type gnode struct {
	Node
	proto  string
	final  string
	dialer string // resolved final name of the dialer node / group
}

// ggroup is a surviving proxy group with resolved members.
type ggroup struct {
	name    string
	typ     string // select url-test fallback load-balance (relay already mapped)
	members []string
	src     Group
	cut     map[string]bool // references removed to break loops
}

type gen struct {
	c         Client
	opt       Options
	nodes     []*gnode
	filtered  []Filtered
	decl      []Group // declared groups (sanitised, deduplicated)
	defaults  bool    // decl are the built-in default groups
	groups    []*ggroup
	groupIdx  map[string]*ggroup
	refs      map[string]string // node original / final name → final name
	byFinal   map[string]*gnode
	known     map[string]bool // every input node name, filtered or not
	warnings  []string
	warned    map[string]bool
	cutMemory map[string]map[string]bool
	// groupAlias maps reserved group names to their renamed form.
	groupAlias map[string]string
	// fl bounds the work of a config file template (nil otherwise)
	fl *fileLimits
}

// Generate renders the subscription for clientID.
func Generate(clientID string, nodes []Node, opt Options) (*Output, error) {
	c, ok := LookupClient(clientID)
	if !ok {
		return nil, fmt.Errorf("unknown subscription client %q", clientID)
	}
	g := newGen(c, nodes, opt)
	var (
		body []byte
		err  error
	)
	switch c.Generator {
	case genMihomo, genClash, genStash:
		body, err = g.clashYAML()
	case genSingBox:
		body, err = g.singBox()
	case genSurge:
		body, err = g.surge()
	case genLoon:
		body, err = g.loon()
	case genQuanX:
		body, err = g.quanX()
	case genURI:
		body, err = g.uriList()
	default:
		err = fmt.Errorf("client %s has no generator", c.ID)
	}
	if err != nil {
		return nil, err
	}
	if len(opt.Override) > 0 && c.Format != "yaml" && c.Format != "json" {
		g.warnf("override ignored: %s output is not a YAML or JSON document", c.Name)
	}
	out := &Output{ContentType: contentType(c.Format), Body: body, Filtered: g.filtered, Warnings: g.warnings}
	out.Headers = g.headers()
	return out, nil
}

func contentType(format string) string {
	switch format {
	case "yaml":
		return "text/yaml; charset=utf-8"
	case "json":
		return "application/json; charset=utf-8"
	}
	return "text/plain; charset=utf-8"
}

func newGen(c Client, nodes []Node, opt Options) *gen {
	g := &gen{c: c, opt: opt, known: map[string]bool{}, warned: map[string]bool{},
		cutMemory: map[string]map[string]bool{}, groupAlias: map[string]string{}}
	g.expandGeo()
	for _, n := range nodes {
		g.known[strings.TrimSpace(n.Name)] = true
		gn := &gnode{Node: n, proto: normProto(n.Spec.Protocol)}
		gn.Spec.Protocol = gn.proto
		if ok, reason := c.Supports(n.Spec); !ok {
			g.filter(gn, reason)
			continue
		}
		if strings.TrimSpace(n.Dialer) != "" && c.Chain == "" {
			g.filter(gn, "client-side chain (dialer) is not supported by "+c.Name)
			continue
		}
		g.nodes = append(g.nodes, gn)
	}
	if c.Groups {
		g.declareGroups()
	}
	// Naming, group pruning and dialer validation depend on each other:
	// iterate until no further node is removed.
	for i := 0; i <= len(nodes)+1; i++ {
		g.assignNames()
		if c.Groups {
			g.buildGroups()
		}
		if !g.checkDialers() {
			break
		}
	}
	return g
}

func (g *gen) filter(n *gnode, reason string) {
	name := strings.TrimSpace(n.Name)
	if name == "" {
		name = n.ID
	}
	if name == "" {
		name = net.JoinHostPort(n.Spec.Server, strconv.Itoa(n.Spec.Port))
	}
	g.filtered = append(g.filtered, Filtered{Node: name, Reason: reason})
}

func (g *gen) warnf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if g.warned[msg] {
		return
	}
	g.warned[msg] = true
	g.warnings = append(g.warnings, msg)
}

// cleanName strips control characters and, for line based formats,
// characters that act as separators.
func (g *gen) cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	switch g.c.Generator {
	case genSurge, genLoon, genQuanX:
		s = strings.NewReplacer(",", "，", "=", "＝", "\"", "＂").Replace(s)
	}
	return s
}

// builtinPolicy reports names that always denote built-in policies (exact case).
func builtinPolicy(name string) bool {
	switch strings.TrimSpace(name) {
	case "DIRECT", "REJECT", "REJECT-DROP":
		return true
	}
	return false
}

// reservedName reports names a group or node may not carry on this client.
func (g *gen) reservedName(name string) bool {
	if builtinPolicy(name) {
		return true
	}
	switch g.c.Generator {
	case genMihomo, genClash, genStash:
		return name == "PASS" || name == "COMPATIBLE"
	case genQuanX: // Quantumult X built-in policies are lower case
		return name == "direct" || name == "reject" || name == "proxy"
	}
	return false
}

// reservedNodeName additionally keeps nodes away from Clash's GLOBAL group.
func (g *gen) reservedNodeName(name string) bool {
	return g.reservedName(name) || name == "GLOBAL"
}

func (g *gen) declareGroups() {
	if len(g.opt.Groups) == 0 {
		g.defaults = true
		return
	}
	seen := map[string]bool{}
	for _, gr := range g.opt.Groups {
		name := g.cleanName(gr.Name)
		switch {
		case name == "":
			g.warnf("proxy group without a name dropped")
			continue
		case builtinPolicy(name):
			g.warnf("proxy group %q dropped: the name denotes a built-in policy", name)
			continue
		case seen[name]:
			g.warnf("duplicate proxy group %q dropped", name)
			continue
		}
		seen[name] = true
		if g.reservedName(name) {
			renamed := name + " 2"
			for i := 3; seen[renamed]; i++ {
				renamed = fmt.Sprintf("%s %d", name, i)
			}
			g.warnf("proxy group %q renamed to %q: the name is reserved by %s", name, renamed, g.c.Name)
			g.groupAlias[name] = renamed
			seen[renamed] = true
			name = renamed
		}
		gr.Name = name
		g.decl = append(g.decl, gr)
	}
}

// groupName maps a (cleaned) group reference through renames.
func (g *gen) groupName(cleaned string) string {
	if a, ok := g.groupAlias[cleaned]; ok {
		return a
	}
	return cleaned
}

func (g *gen) declaredGroupNames() map[string]bool {
	out := map[string]bool{}
	if !g.c.Groups {
		return out
	}
	if g.defaults {
		out[defaultGroupSel], out[defaultGroupURL] = true, true
		return out
	}
	for _, d := range g.decl {
		out[d.Name] = true
	}
	return out
}

func (g *gen) assignNames() {
	used := g.declaredGroupNames()
	g.refs, g.byFinal = map[string]string{}, map[string]*gnode{}
	for _, n := range g.nodes {
		base := g.cleanName(n.Name)
		if base == "" {
			base = net.JoinHostPort(n.Spec.Server, strconv.Itoa(n.Spec.Port))
		}
		name := base
		for i := 2; used[name] || g.reservedNodeName(name); i++ {
			name = fmt.Sprintf("%s %d", base, i)
		}
		used[name] = true
		n.final = name
		g.byFinal[name] = n
	}
	// References by original name resolve to the first node carrying it.
	for _, n := range g.nodes {
		for _, k := range []string{strings.TrimSpace(n.Name), g.cleanName(n.Name)} {
			if _, ok := g.refs[k]; !ok && k != "" {
				g.refs[k] = n.final
			}
		}
	}
	for _, n := range g.nodes {
		if _, ok := g.refs[n.final]; !ok {
			g.refs[n.final] = n.final
		}
	}
}

// special maps DIRECT / REJECT style policies for the client. is reports
// whether name is a built-in policy at all; ok whether it is usable here.
func (g *gen) special(name string, inGroup bool) (mapped string, ok, is bool) {
	u := strings.ToUpper(strings.TrimSpace(name))
	if u != "DIRECT" && u != "REJECT" && u != "REJECT-DROP" {
		return "", false, false
	}
	switch g.c.Generator {
	case genSingBox:
		if u == "DIRECT" {
			return "DIRECT", true, true
		}
		if inGroup { // sing-box ≥1.11 expresses reject as a rule action, not an outbound
			return "", false, true
		}
		return u, true, true
	case genQuanX:
		if u == "DIRECT" {
			return "direct", true, true
		}
		return "reject", true, true
	case genClash, genStash, genLoon:
		if u == "REJECT-DROP" {
			u = "REJECT"
		}
	}
	return u, true, true
}

func (g *gen) defaultGroups() []Group {
	names := make([]string, 0, len(g.nodes))
	for _, n := range g.nodes {
		names = append(names, n.final)
	}
	sel := append([]string{defaultGroupURL}, names...)
	sel = append(sel, "DIRECT")
	return []Group{
		{Name: defaultGroupSel, Type: "select", Proxies: sel},
		{Name: defaultGroupURL, Type: "url-test", Proxies: names, URL: defaultTestURL, IntervalSec: defaultInterval, Tolerance: 50},
	}
}

func (g *gen) buildGroups() {
	decl := g.decl
	if g.defaults {
		decl = g.defaultGroups()
	}
	var groups []*ggroup
	alive := map[string]*ggroup{}
	for _, d := range decl {
		typ := strings.ToLower(strings.TrimSpace(d.Type))
		switch typ {
		case "select", "url-test", "fallback", "load-balance":
		case "relay":
			if g.c.Chain == "" {
				g.warnf("proxy group %q (relay) dropped: client-side chains are not supported by %s", d.Name, g.c.Name)
				continue
			}
			// Mihomo deprecated the relay group type; chains are expressed with
			// per-node dialer-proxy (detour / underlying-proxy on other clients),
			// so the group itself is rendered as a plain selector.
			g.warnf("proxy group %q (relay) rendered as select; chaining uses per-node %s", d.Name, g.c.Chain)
			typ = "select"
		default:
			g.warnf("proxy group %q has unknown type %q, rendered as select", d.Name, d.Type)
			typ = "select"
		}
		if g.cutMemory[d.Name] == nil {
			g.cutMemory[d.Name] = map[string]bool{}
		}
		gg := &ggroup{name: d.Name, typ: typ, src: d, cut: g.cutMemory[d.Name]}
		groups = append(groups, gg)
		alive[gg.name] = gg
	}
	for changed := true; changed; {
		changed = false
		for _, gg := range groups {
			if alive[gg.name] == nil {
				continue
			}
			var members []string
			seen := map[string]bool{}
			for _, m := range gg.src.Proxies {
				r, ok := g.resolveMember(m, gg, alive)
				if ok && !seen[r] {
					seen[r] = true
					members = append(members, r)
				}
			}
			gg.members = members
			if len(members) == 0 {
				delete(alive, gg.name)
				changed = true
			}
		}
		if !changed {
			changed = g.breakCycles(groups, alive)
		}
	}
	g.groups, g.groupIdx = nil, alive
	for _, gg := range groups {
		if alive[gg.name] != nil {
			g.groups = append(g.groups, gg)
		}
	}
}

func (g *gen) resolveMember(m string, self *ggroup, alive map[string]*ggroup) (string, bool) {
	m = strings.TrimSpace(m)
	cm := g.cleanName(m)
	gname := g.groupName(cm)
	if m == "" || gname == self.name || self.cut[gname] {
		return "", false
	}
	builtin := func() (string, bool) {
		s, ok, _ := g.special(m, true)
		if !ok {
			g.warnf("proxy group %q: %s removed (not usable inside groups for %s)", self.name, strings.ToUpper(m), g.c.Name)
		}
		return s, ok
	}
	if builtinPolicy(m) {
		return builtin()
	}
	if alive[gname] != nil {
		return gname, true
	}
	if g.defaults {
		if _, ok := g.byFinal[m]; ok {
			return m, true
		}
	}
	for _, k := range []string{m, cm} {
		if f, ok := g.refs[k]; ok {
			return f, true
		}
	}
	if builtinPolicy(strings.ToUpper(m)) { // lenient: "direct", "Reject", …
		return builtin()
	}
	if !g.known[m] && !g.declaredGroupNames()[gname] {
		g.warnf("proxy group %q references unknown proxy %q", self.name, m)
	}
	return "", false
}

// breakCycles removes group references that form loops.
func (g *gen) breakCycles(groups []*ggroup, alive map[string]*ggroup) bool {
	state := map[string]int{} // 1 = on stack, 2 = done
	changed := false
	var visit func(gg *ggroup)
	visit = func(gg *ggroup) {
		state[gg.name] = 1
		kept := make([]string, 0, len(gg.members))
		for _, m := range gg.members {
			if child := alive[m]; child != nil {
				if state[m] == 1 {
					g.warnf("proxy group %q: reference to %q removed to break a loop", gg.name, m)
					gg.cut[m] = true
					changed = true
					continue
				}
				if state[m] == 0 {
					visit(child)
				}
			}
			kept = append(kept, m)
		}
		gg.members = kept
		state[gg.name] = 2
	}
	for _, gg := range groups {
		if alive[gg.name] != nil && state[gg.name] == 0 {
			visit(gg)
		}
	}
	return changed
}

func (g *gen) resolveDialer(d string) (string, bool) {
	cd := g.cleanName(d)
	if gname := g.groupName(cd); g.groupIdx[gname] != nil {
		return gname, true
	}
	for _, k := range []string{d, cd} {
		if f, ok := g.refs[k]; ok {
			return f, true
		}
	}
	return "", false
}

// checkDialers validates client-side chains; it reports whether nodes were removed.
func (g *gen) checkDialers() bool {
	changed := false
	var kept []*gnode
	for _, n := range g.nodes {
		n.dialer = ""
		d := strings.TrimSpace(n.Dialer)
		if d == "" {
			kept = append(kept, n)
			continue
		}
		target, ok := g.resolveDialer(d)
		switch {
		case !ok:
			g.filter(n, fmt.Sprintf("dialer %q is not available for %s", d, g.c.Name))
			changed = true
			continue
		case target == n.final:
			g.filter(n, "dialer refers to the node itself")
			changed = true
			continue
		}
		n.dialer = target
		kept = append(kept, n)
	}
	g.nodes = kept
	if changed {
		return true
	}
	kept = nil
	for _, n := range g.nodes {
		if n.dialer != "" && g.dialerLoops(n) {
			g.filter(n, "dialer chain loops back to the node")
			changed = true
			continue
		}
		kept = append(kept, n)
	}
	g.nodes = kept
	return changed
}

func (g *gen) dialerLoops(start *gnode) bool {
	visited := map[string]bool{}
	var walk func(name string) bool
	walk = func(name string) bool {
		if name == start.final {
			return true
		}
		if visited[name] {
			return false
		}
		visited[name] = true
		if gg := g.groupIdx[name]; gg != nil {
			for _, m := range gg.members {
				if walk(m) {
					return true
				}
			}
			return false
		}
		if n := g.byFinal[name]; n != nil && n.dialer != "" {
			return walk(n.dialer)
		}
		return false
	}
	return walk(start.dialer)
}

// ---------------------------------------------------------------------------
// Rules
// ---------------------------------------------------------------------------

type rule struct {
	typ, payload, target string
	noResolve            bool
	raw                  string
}

func parseRule(line string) (rule, error) {
	parts := strings.Split(line, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	r := rule{typ: strings.ToUpper(parts[0]), raw: line}
	switch r.typ {
	case "MATCH", "FINAL":
		if len(parts) < 2 || parts[1] == "" {
			return r, errors.New("missing target")
		}
		r.typ, r.target = "MATCH", parts[1]
		return r, nil
	case "AND", "OR", "NOT", "SUB-RULE":
		return r, errors.New("logical rules are not supported")
	}
	if len(parts) < 3 || parts[1] == "" || parts[2] == "" {
		return r, errors.New("expected TYPE,PAYLOAD,TARGET")
	}
	r.payload, r.target = parts[1], parts[2]
	for _, o := range parts[3:] {
		if strings.EqualFold(o, "no-resolve") {
			r.noResolve = true
		}
	}
	return r, nil
}

func (g *gen) resolveTarget(t string) (string, bool) {
	t = strings.TrimSpace(t)
	if builtinPolicy(t) {
		s, ok, _ := g.special(t, false)
		return s, ok
	}
	if gg := g.groupIdx[g.groupName(g.cleanName(t))]; gg != nil {
		return gg.name, true
	}
	for _, k := range []string{t, g.cleanName(t)} {
		if f, ok := g.refs[k]; ok {
			return f, true
		}
	}
	if s, ok, is := g.special(t, false); is { // lenient case-insensitive built-ins
		return s, ok
	}
	return "", false
}

// rules returns the client-supported rules with resolved targets; rules after
// MATCH are unreachable and dropped.
func (g *gen) rules() []rule {
	lines := g.opt.Rules
	if len(lines) == 0 {
		t := "DIRECT"
		if len(g.groups) > 0 {
			t = g.groups[0].name
		}
		lines = []string{"MATCH," + t}
	}
	var out []rule
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "//") {
			continue
		}
		r, err := parseRule(l)
		if err != nil {
			g.warnf("rule %q dropped: %v", l, err)
			continue
		}
		if !contains(g.c.RuleTypes, r.typ) {
			g.warnf("rule %q dropped: %s rules are not supported by %s", l, r.typ, g.c.Name)
			continue
		}
		t, ok := g.resolveTarget(r.target)
		if !ok {
			g.warnf("rule %q dropped: target %q is not available", l, r.target)
			continue
		}
		r.target = t
		out = append(out, r)
		if r.typ == "MATCH" {
			break
		}
	}
	return out
}

func (g *gen) provider(name string) (RuleProvider, bool) {
	for _, p := range g.opt.RuleProviders {
		if strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(name)) {
			return p, true
		}
	}
	return RuleProvider{}, false
}

func groupURL(gr *ggroup) string {
	if u := strings.TrimSpace(gr.src.URL); u != "" {
		return u
	}
	return defaultTestURL
}

func groupInterval(gr *ggroup) int {
	if gr.src.IntervalSec > 0 {
		return gr.src.IntervalSec
	}
	return defaultInterval
}

// ---------------------------------------------------------------------------
// Headers
// ---------------------------------------------------------------------------

func (g *gen) headers() map[string]string {
	h := map[string]string{}
	if u := g.opt.Userinfo; u != nil {
		v := fmt.Sprintf("upload=%d; download=%d; total=%d", u.Upload, u.Download, u.Total)
		if u.Expire != nil && !u.Expire.IsZero() {
			v += fmt.Sprintf("; expire=%d", u.Expire.Unix())
		}
		h["Subscription-Userinfo"] = v
	}
	hours := g.opt.UpdateIntervalHours
	if hours <= 0 {
		hours = 24
	}
	h["Profile-Update-Interval"] = strconv.Itoa(hours)
	switch g.c.Format {
	case "yaml", "json", "conf":
		name := strings.TrimSpace(g.opt.ProfileName)
		if name == "" {
			name = "Mahiru"
		}
		h["Content-Disposition"] = "attachment; filename*=UTF-8''" + pctEncode(name)
	}
	if len(g.warnings) > 0 {
		h["X-Mahiru-Warnings"] = warningsHeader(g.warnings)
	}
	return h
}

// warningsHeader renders warnings as an ASCII-only JSON array.
func warningsHeader(ws []string) string {
	if len(ws) > maxWarnHeader {
		rest := len(ws) - maxWarnHeader
		ws = append(append([]string{}, ws[:maxWarnHeader]...), fmt.Sprintf("… %d more", rest))
	}
	var b strings.Builder
	b.WriteByte('[')
	for i, w := range ws {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(asciiQuote(w))
	}
	b.WriteByte(']')
	return b.String()
}

func asciiQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04x`, r)
		case r < 0x80:
			b.WriteRune(r)
		case r > 0xffff:
			r -= 0x10000
			fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// pctEncode percent-encodes everything except RFC 3986 unreserved characters.
func pctEncode(s string) string {
	const hexd = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexd[c>>4])
		b.WriteByte(hexd[c&15])
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// URI list formats
// ---------------------------------------------------------------------------

func (g *gen) uriList() ([]byte, error) {
	var lines []string
	for _, n := range g.nodes {
		node := n.Node
		node.Name = n.final
		u, err := ToURI(node)
		if err != nil { // capability checks should have caught this
			g.filter(n, err.Error())
			continue
		}
		lines = append(lines, u)
	}
	text := strings.Join(lines, "\n")
	if len(lines) > 0 {
		text += "\n"
	}
	if g.c.Format == "base64" {
		return []byte(base64.StdEncoding.EncodeToString([]byte(text))), nil
	}
	return []byte(text), nil
}
