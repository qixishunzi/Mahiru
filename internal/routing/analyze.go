package routing

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"mahiru/internal/core"
	"mahiru/internal/model"
	"mahiru/internal/sitelists"
)

var reCache sync.Map

func compileRegex(s string) (*regexp.Regexp, error) {
	if v, ok := reCache.Load(s); ok {
		return v.(*regexp.Regexp), nil
	}
	if len(s) > 512 {
		return nil, fmt.Errorf("regex too long")
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return nil, err
	}
	reCache.Store(s, re)
	return re, nil
}

func parseCIDR(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

func parsePort(s string) (int, int, error) {
	s = strings.TrimSpace(s)
	a, b, found := strings.Cut(s, "-")
	if !found {
		a, b, found = strings.Cut(s, ":")
	}
	lo, err := strconv.Atoi(strings.TrimSpace(a))
	if err != nil || lo < 0 || lo > 65535 {
		return 0, 0, fmt.Errorf("bad port")
	}
	hi := lo
	if found {
		hi, err = strconv.Atoi(strings.TrimSpace(b))
		if err != nil || hi < lo || hi > 65535 {
			return 0, 0, fmt.Errorf("bad port range")
		}
	}
	return lo, hi, nil
}

// SimInput is a simulated connection.
type SimInput struct {
	Identity   string `json:"identity"`
	InboundTag string `json:"inbound_tag"`
	Domain     string `json:"domain"`
	IP         string `json:"ip"`
	Port       int    `json:"port"`
	Network    string `json:"network"`
	Protocol   string `json:"protocol"`
	SourceIP   string `json:"source_ip"`
	SourcePort int    `json:"source_port"`
}

// TraceStep records the evaluation of one rule.
type TraceStep struct {
	Index    int    `json:"index"`
	PolicyID string `json:"policy_id,omitempty"`
	RuleID   string `json:"rule_id,omitempty"`
	RuleName string `json:"rule_name"`
	Scope    string `json:"scope"`
	Matched  bool   `json:"matched"`
	Reason   string `json:"reason"`
}

// SimResult is the outcome of a simulation.
type SimResult struct {
	Action  string      `json:"action"` // outbound tag or "block"
	Matched *TraceStep  `json:"matched"`
	Trace   []TraceStep `json:"trace"`
}

// GeoLookup answers GeoSite / GeoIP conditions for the simulator (the
// panel's geo databases); nil, or a lookup that fails, leaves them "unknown".
var GeoLookup interface {
	Site(code, domain string) (bool, error)
	IP(code string, ip netip.Addr) (bool, error)
}

// Simulate evaluates compiled rules in order. GeoIP/GeoSite conditions are
// looked up in the geo databases (GeoLookup); without them they are
// reported as "unknown" (treated as not matching), which the UI shows.
func Simulate(res *Result, sets map[string]core.RuleSetRef, in SimInput) SimResult {
	out := SimResult{}
	for i, r := range res.Rules {
		ok, reason := matchRule(r, sets, in)
		o := Origin{Name: r.Name}
		if i < len(res.Origins) {
			o = res.Origins[i]
		}
		step := TraceStep{Index: i, PolicyID: o.PolicyID, RuleID: o.RuleID, RuleName: o.Name, Scope: o.Scope, Matched: ok, Reason: reason}
		out.Trace = append(out.Trace, step)
		if ok {
			s := step
			out.Matched = &s
			if r.Block {
				out.Action = "block"
			} else if r.BalancerTag != "" {
				out.Action = r.BalancerTag
			} else {
				out.Action = r.OutboundTag
			}
			return out
		}
	}
	if res.FinalBlock {
		out.Action = "block"
	} else {
		out.Action = res.FinalTag
	}
	return out
}

func domainMatch(m model.RouteMatch, sets map[string]core.RuleSetRef, d string) (bool, bool) {
	d = strings.ToLower(strings.TrimSuffix(d, "."))
	has := false
	full, suffix, kw, rx := m.Domain, m.DomainSuffix, m.DomainKeyword, m.DomainRegex
	for _, t := range m.RuleSets {
		if rs, ok := sets[t]; ok {
			full = append(append([]string{}, full...), rs.Domains...)
			suffix = append(append([]string{}, suffix...), rs.Suffix...)
			kw = append(append([]string{}, kw...), rs.Keyword...)
			rx = append(append([]string{}, rx...), rs.Regex...)
		}
	}
	if len(full)+len(suffix)+len(kw)+len(rx)+len(m.GeoSite) > 0 {
		has = true
	}
	if d == "" {
		return false, has
	}
	for _, f := range full {
		if strings.EqualFold(f, d) {
			return true, has
		}
	}
	for _, s := range suffix {
		s = strings.ToLower(strings.TrimPrefix(s, "."))
		if d == s || strings.HasSuffix(d, "."+s) {
			return true, has
		}
	}
	for _, k := range kw {
		if strings.Contains(d, strings.ToLower(k)) {
			return true, has
		}
	}
	for _, r := range rx {
		if re, err := compileRegex(r); err == nil && re.MatchString(d) {
			return true, has
		}
	}
	return false, has
}

func ipMatch(m model.RouteMatch, sets map[string]core.RuleSetRef, ip string) (bool, bool) {
	cidrs := append([]string{}, m.IPCIDR...)
	for _, t := range m.RuleSets {
		if rs, ok := sets[t]; ok {
			cidrs = append(cidrs, rs.CIDRs...)
		}
	}
	has := len(cidrs)+len(m.GeoIP) > 0
	if ip == "" {
		return false, has
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false, has
	}
	for _, c := range cidrs {
		if p, err := parseCIDR(c); err == nil && p.Contains(a.Unmap()) {
			return true, has
		}
	}
	return false, has
}

func portIn(list []string, port int) bool {
	for _, p := range list {
		lo, hi, err := parsePort(p)
		if err == nil && port >= lo && port <= hi {
			return true
		}
	}
	return false
}

func matchRule(r core.Rule, sets map[string]core.RuleSetRef, in SimInput) (bool, string) {
	m := r.Match
	if len(r.Identities) > 0 && !contains(r.Identities, in.Identity) {
		return false, "user does not match"
	}
	if len(m.InboundTags) > 0 && !contains(m.InboundTags, in.InboundTag) {
		return false, "inbound does not match"
	}
	if m.Network != "" && in.Network != "" && m.Network != in.Network {
		return false, "network does not match"
	}
	if len(m.Port) > 0 && !portIn(m.Port, in.Port) {
		return false, "port does not match"
	}
	if len(m.SourcePort) > 0 && !portIn(m.SourcePort, in.SourcePort) {
		return false, "source port does not match"
	}
	if len(m.Protocol) > 0 && !contains(m.Protocol, in.Protocol) {
		return false, "protocol does not match"
	}
	if len(m.SourceIP) > 0 {
		ok := false
		if a, err := netip.ParseAddr(in.SourceIP); err == nil {
			for _, c := range m.SourceIP {
				if p, err := parseCIDR(c); err == nil && p.Contains(a.Unmap()) {
					ok = true
				}
			}
		}
		if !ok {
			return false, "source IP does not match"
		}
	}
	if m.IPVersion != 0 && in.IP != "" {
		if a, err := netip.ParseAddr(in.IP); err == nil && ((m.IPVersion == 4) != a.Unmap().Is4()) {
			return false, "IP version does not match"
		}
	}
	dOK, dHas := domainMatch(m, sets, in.Domain)
	iOK, iHas := ipMatch(m, sets, in.IP)
	if dHas || iHas {
		if dOK || iOK {
			return true, "destination matched"
		}
		if len(m.GeoIP)+len(m.GeoSite) > 0 {
			hit, err := geoMatch(m, in)
			switch {
			case hit != "":
				return true, "destination matched (" + hit + ")"
			case err != nil:
				return false, "geo conditions could not be evaluated: " + err.Error()
			}
			return false, "destination does not match"
		}
		return false, "destination does not match"
	}
	return true, "all conditions matched"
}

// geoMatch looks the destination up in the rule's GeoSite / GeoIP lists;
// it returns the list that matched, or an error when they cannot be read.
func geoMatch(m model.RouteMatch, in SimInput) (string, error) {
	if GeoLookup == nil {
		return "", errors.New("no geo databases")
	}
	d := strings.ToLower(strings.TrimSuffix(in.Domain, "."))
	if d != "" {
		for _, code := range m.GeoSite {
			ok, err := GeoLookup.Site(code, d)
			if err != nil {
				return "", err
			}
			if ok {
				return "geosite:" + code, nil
			}
		}
	}
	if a, err := netip.ParseAddr(in.IP); err == nil {
		for _, code := range m.GeoIP {
			ok, err := GeoLookup.IP(code, a)
			if err != nil {
				return "", err
			}
			if ok {
				return "geoip:" + code, nil
			}
		}
	}
	return "", nil
}

// Analyze reports shadowed and conflicting rules within one policy (in order).
func Analyze(rules []model.RoutingRule) []Issue {
	var issues []Issue
	var active []model.RoutingRule
	for _, r := range rules {
		if r.Enabled {
			active = append(active, r)
		}
	}
	for j := range active {
		var partial *Issue // an earlier, wider rule takes some of j's sites
		found := false
		for i := 0; i < j; i++ {
			a, b := active[i], active[j]
			if !covers(a.Match.V, b.Match.V) {
				if w, n := widerSite(a.Match.V.GeoSite, b.Match.V.GeoSite); partial == nil && w != "" && !sameAction(a.Action.V, b.Action.V) {
					partial = &Issue{PolicyID: b.PolicyID, RuleID: b.ID, OtherRuleID: a.ID, Kind: "overlap",
						Message: fmt.Sprintf("part of rule %q (geosite:%s) is matched first by earlier rule %q (geosite:%s holds those sites); move %q above it",
							nameOf(b), n, nameOf(a), w, nameOf(b))}
				}
				continue
			}
			found = true
			if sameAction(a.Action.V, b.Action.V) {
				issues = append(issues, Issue{PolicyID: b.PolicyID, RuleID: b.ID, OtherRuleID: a.ID, Kind: "shadowed",
					Message: fmt.Sprintf("rule %q never matches: earlier rule %q matches everything it matches", nameOf(b), nameOf(a))})
			} else if covers(b.Match.V, a.Match.V) {
				issues = append(issues, Issue{PolicyID: b.PolicyID, RuleID: b.ID, OtherRuleID: a.ID, Kind: "conflict",
					Message: fmt.Sprintf("rule %q has the same conditions as %q but a different action; only %q applies", nameOf(b), nameOf(a), nameOf(a))})
			} else {
				issues = append(issues, Issue{PolicyID: b.PolicyID, RuleID: b.ID, OtherRuleID: a.ID, Kind: "shadowed",
					Message: fmt.Sprintf("rule %q is unreachable: earlier rule %q covers its conditions", nameOf(b), nameOf(a))})
			}
			break
		}
		if !found && partial != nil {
			issues = append(issues, *partial)
		}
	}
	return issues
}

func nameOf(r model.RoutingRule) string {
	if r.Name != "" {
		return r.Name
	}
	return r.ID
}

func sameAction(a, b model.RouteAction) bool {
	return a.Type == b.Type && a.OutboundID == b.OutboundID && a.NodeID == b.NodeID && a.ChainID == b.ChainID &&
		a.EgressIP == b.EgressIP && a.Interface == b.Interface && strings.Join(a.Members, ",") == strings.Join(b.Members, ",")
}

// covers reports whether every connection matched by b is also matched by a
// (conservative: returns false when unsure).
func covers(a, b model.RouteMatch) bool {
	// AND categories: a's condition must be empty or a superset of b's.
	if !setCovers(a.Users, b.Users) || !setCovers(a.UserGroups, b.UserGroups) || !setCovers(a.InboundTags, b.InboundTags) ||
		!setCovers(a.Protocol, b.Protocol) {
		return false
	}
	if a.Network != "" && a.Network != b.Network {
		return false
	}
	if a.IPVersion != 0 && a.IPVersion != b.IPVersion {
		return false
	}
	if !portsCover(a.Port, b.Port) || !portsCover(a.SourcePort, b.SourcePort) || !cidrsCover(a.SourceIP, b.SourceIP) {
		return false
	}
	// destination (OR) category: when a specifies any destination filter,
	// b must also specify a destination filter and EVERY destination element
	// of b must be contained in a's destination union.
	if !hasDest(a) {
		return true
	}
	if !hasDest(b) {
		return false
	}
	for _, d := range b.Domain {
		if !domainCovered(a, d) {
			return false
		}
	}
	for _, s := range b.DomainSuffix {
		if !suffixCovered(a, s) {
			return false
		}
	}
	for _, k := range b.DomainKeyword {
		if !keywordCovered(a, k) {
			return false
		}
	}
	for _, rx := range b.DomainRegex {
		if !contains(a.DomainRegex, rx) {
			return false
		}
	}
	for _, gs := range b.GeoSite {
		if !containsFold(a.GeoSite, gs) {
			return false
		}
	}
	for _, gi := range b.GeoIP {
		if !containsFold(a.GeoIP, gi) {
			return false
		}
	}
	for _, rs := range b.RuleSets {
		if !contains(a.RuleSets, rs) {
			return false
		}
	}
	for _, asn := range b.ASN {
		if !containsInt(a.ASN, asn) {
			return false
		}
	}
	if len(b.IPCIDR) > 0 && (len(a.IPCIDR) == 0 || !cidrsCover(a.IPCIDR, b.IPCIDR)) {
		return false
	}
	return true
}

func hasDest(m model.RouteMatch) bool {
	return len(m.Domain)+len(m.DomainSuffix)+len(m.DomainKeyword)+len(m.DomainRegex)+len(m.IPCIDR)+
		len(m.GeoIP)+len(m.GeoSite)+len(m.RuleSets)+len(m.ASN) > 0
}

func setCovers(a, b []string) bool {
	if len(a) == 0 {
		return true
	}
	if len(b) == 0 {
		return false
	}
	for _, x := range b {
		if !contains(a, x) {
			return false
		}
	}
	return true
}

func domainCovered(a model.RouteMatch, d string) bool {
	d = strings.ToLower(d)
	for _, f := range a.Domain {
		if strings.EqualFold(f, d) {
			return true
		}
	}
	for _, s := range a.DomainSuffix {
		s = strings.ToLower(strings.TrimPrefix(s, "."))
		if d == s || strings.HasSuffix(d, "."+s) {
			return true
		}
	}
	for _, k := range a.DomainKeyword {
		if strings.Contains(d, strings.ToLower(k)) {
			return true
		}
	}
	return false
}

func suffixCovered(a model.RouteMatch, s string) bool {
	s = strings.ToLower(strings.TrimPrefix(s, "."))
	for _, x := range a.DomainSuffix {
		x = strings.ToLower(strings.TrimPrefix(x, "."))
		if s == x || strings.HasSuffix(s, "."+x) {
			return true
		}
	}
	for _, k := range a.DomainKeyword {
		if strings.Contains(s, strings.ToLower(k)) {
			return true
		}
	}
	return false
}

func keywordCovered(a model.RouteMatch, k string) bool {
	k = strings.ToLower(k)
	for _, ak := range a.DomainKeyword {
		if ak != "" && strings.Contains(k, strings.ToLower(ak)) {
			return true
		}
	}
	return false
}

func containsFold(list []string, target string) bool {
	for _, x := range list {
		if strings.EqualFold(x, target) {
			return true
		}
	}
	return false
}

func containsInt(list []int, target int) bool {
	for _, x := range list {
		if x == target {
			return true
		}
	}
	return false
}

func portsCover(a, b []string) bool {
	if len(a) == 0 {
		return true
	}
	if len(b) == 0 {
		return false
	}
	for _, p := range b {
		lo, hi, err := parsePort(p)
		if err != nil {
			return false
		}
		ok := false
		for _, q := range a {
			alo, ahi, err := parsePort(q)
			if err == nil && alo <= lo && ahi >= hi {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func cidrsCover(a, b []string) bool {
	if len(a) == 0 {
		return true
	}
	if len(b) == 0 {
		return false
	}
	for _, x := range b {
		pb, err := parseCIDR(x)
		if err != nil {
			return false
		}
		ok := false
		for _, y := range a {
			pa, err := parseCIDR(y)
			if err == nil && pa.Bits() <= pb.Bits() && pa.Contains(pb.Addr()) {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// DetectOutboundLoops finds cycles through via_outbound_id and group members.
func DetectOutboundLoops(outs map[string]*model.Outbound) []Issue {
	var issues []Issue
	color := map[string]int{}
	var visit func(id string, path []string) bool
	visit = func(id string, path []string) bool {
		switch color[id] {
		case 1:
			issues = append(issues, Issue{Kind: "loop", Message: "outbound reference loop: " + strings.Join(append(path, id), " → ")})
			return true
		case 2:
			return false
		}
		color[id] = 1
		o := outs[id]
		if o != nil {
			next := append([]string{}, o.Members.V...)
			if v := model.Deref(o.ViaOutboundID); v != "" {
				next = append(next, v)
			}
			if f := model.Deref(o.FallbackID); f != "" {
				next = append(next, f)
			}
			for _, n := range next {
				if visit(n, append(path, id)) {
					color[id] = 2
					return true
				}
			}
		}
		color[id] = 2
		return false
	}
	for id := range outs {
		if color[id] == 0 {
			visit(id, nil)
		}
	}
	return issues
}

// WiderSites lists geosite lists that hold another list's sites (see sitelists.Wider).
var WiderSites = sitelists.Wider

// widerSite returns a list of a that holds sites of a list n of b.
func widerSite(a, b []string) (wide, narrow string) {
	for _, w := range a {
		if contains(b, w) {
			continue
		}
		for _, s := range WiderSites[w] {
			if contains(b, s) {
				return w, s
			}
		}
	}
	return "", ""
}
