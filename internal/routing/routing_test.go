package routing

import (
	"net/netip"
	"strings"
	"testing"

	"mahiru/internal/core"
	"mahiru/internal/model"
)

func rule(id, name string, prio int, m model.RouteMatch, a model.RouteAction) model.RoutingRule {
	return model.RoutingRule{Base: model.Base{ID: id}, Name: name, Priority: prio, Enabled: true, Match: model.J(m), Action: model.J(a)}
}

func outbounds() map[string]*model.Outbound {
	return map[string]*model.Outbound{
		"out_land":  {Base: model.Base{ID: "out_land"}, Tag: "landing-us", Kind: model.OutboundLanding, NodeID: model.Ptr("nod_us"), Enabled: true},
		"out_ai":    {Base: model.Base{ID: "out_ai"}, Tag: "landing-ai", Kind: model.OutboundProxy, Enabled: true},
		"out_media": {Base: model.Base{ID: "out_media"}, Tag: "landing-media", Kind: model.OutboundProxy, Enabled: true},
	}
}

// Scenario 5/6/7: one real inbound, three logical nodes (direct, full relay,
// AI split) and two users with different dedicated exits.
func scenarioEnv() *Env {
	nodes := map[string]*model.Node{
		"nod_direct": {Base: model.Base{ID: "nod_direct"}, Name: "direct"},
		"nod_relay":  {Base: model.Base{ID: "nod_relay"}, Name: "relay", OutboundID: model.Ptr("out_land")},
		"nod_ai":     {Base: model.Base{ID: "nod_ai"}, Name: "ai-split", RoutingPolicyID: model.Ptr("rtp_ai")},
	}
	ids := []IdentityRef{
		{Identity: "u.usr_a.nod_direct", UserID: "usr_a", NodeID: "nod_direct", PlanIDs: []string{"pln_1"}},
		{Identity: "u.usr_a.nod_relay", UserID: "usr_a", NodeID: "nod_relay", PlanIDs: []string{"pln_1"}},
		{Identity: "u.usr_a.nod_ai", UserID: "usr_a", NodeID: "nod_ai", PlanIDs: []string{"pln_1"}},
		{Identity: "u.usr_b.nod_direct", UserID: "usr_b", NodeID: "nod_direct", GroupID: "ugr_vip", PlanIDs: []string{"pln_2"}},
	}
	global := Policy{Policy: model.RoutingPolicy{Base: model.Base{ID: "rtp_global"}, Name: "global", Scope: model.ScopeGlobal, Enabled: true, Inherit: true},
		Rules: []model.RoutingRule{
			rule("rtr_ads", "ads", 1, model.RouteMatch{DomainSuffix: []string{"ads.example"}}, model.RouteAction{Type: "block"}),
			rule("rtr_media", "media", 2, model.RouteMatch{DomainSuffix: []string{"media.example"}}, model.RouteAction{Type: "outbound", OutboundID: "out_media"}),
		}}
	ai := Policy{Policy: model.RoutingPolicy{Base: model.Base{ID: "rtp_ai"}, Name: "ai", Scope: model.ScopeGlobal, Enabled: false, Inherit: true},
		Rules: []model.RoutingRule{rule("rtr_ai", "ai", 1, model.RouteMatch{DomainSuffix: []string{"openai.com"}}, model.RouteAction{Type: "outbound", OutboundID: "out_ai"})}}
	// referenced from the node: only the node reference should apply, so enable it
	ai.Policy.Enabled = true
	ai.Policy.Scope = model.ScopeServer
	ai.Policy.ScopeID = model.Ptr("srv_other") // does not apply server-wide here
	return &Env{
		ServerID: "srv_1", CoreID: "cor_1",
		Inbounds:   []InboundRef{{ID: "inb_1", Tags: []string{"in-1"}}},
		Identities: ids, Nodes: nodes, Outbounds: outbounds(),
		Policies: []Policy{global, ai},
		Exits: []model.UserExitBinding{
			{Base: model.Base{ID: "uex_b"}, SubjectKind: "user", SubjectID: "usr_b", Name: "b-exit", ExitKind: "egress_ip", EgressIP: "203.0.113.9", Scope: "all", Enabled: true},
		},
	}
}

func sim(t *testing.T, res *Result, in SimInput) string {
	t.Helper()
	return Simulate(res, map[string]core.RuleSetRef{}, in).Action
}

func TestScenarioLogicalSubNodesAndExits(t *testing.T) {
	res := Compile(scenarioEnv())
	if len(res.Issues) > 0 {
		t.Fatalf("unexpected issues: %+v", res.Issues)
	}
	cases := []struct {
		name string
		in   SimInput
		want string
	}{
		{"direct node default", SimInput{Identity: "u.usr_a.nod_direct", Domain: "example.com", Port: 443}, "direct"},
		{"relay node catch-all", SimInput{Identity: "u.usr_a.nod_relay", Domain: "example.com", Port: 443}, "landing-us"},
		{"relay node beats global media", SimInput{Identity: "u.usr_a.nod_relay", Domain: "x.media.example"}, "landing-us"},
		{"ai node splits openai", SimInput{Identity: "u.usr_a.nod_ai", Domain: "api.openai.com"}, "landing-ai"},
		{"ai node other traffic falls through", SimInput{Identity: "u.usr_a.nod_ai", Domain: "example.com"}, "direct"},
		{"global media for direct node", SimInput{Identity: "u.usr_a.nod_direct", Domain: "cdn.media.example"}, "landing-media"},
		{"global ads block", SimInput{Identity: "u.usr_a.nod_direct", Domain: "ads.example"}, "block"},
		{"user b dedicated egress", SimInput{Identity: "u.usr_b.nod_direct", Domain: "example.com"}, "egress-" + shortHash("203.0.113.9")},
	}
	for _, c := range cases {
		if got := sim(t, res, c.in); got != c.want {
			t.Errorf("%s: got %s want %s", c.name, got, c.want)
		}
	}
	if len(res.Synthetic) != 1 || res.Synthetic[0].SourceIP != "203.0.113.9" {
		t.Fatalf("expected one synthetic egress outbound, got %+v", res.Synthetic)
	}
	used := map[string]bool{}
	for _, u := range res.UsedOutbounds {
		used[u] = true
	}
	if !used["out_land"] || !used["out_ai"] || !used["out_media"] {
		t.Fatalf("used outbounds: %v", res.UsedOutbounds)
	}
}

func TestInheritFalseStopsFallthrough(t *testing.T) {
	env := scenarioEnv()
	env.Policies = append(env.Policies, Policy{Policy: model.RoutingPolicy{Base: model.Base{ID: "rtp_user_a"}, Name: "a only",
		Scope: model.ScopeUser, ScopeID: model.Ptr("usr_a"), Enabled: true, Inherit: false,
		DefaultAction: model.J(model.RouteAction{Type: "outbound", OutboundID: "out_ai"})}})
	res := Compile(env)
	if got := sim(t, res, SimInput{Identity: "u.usr_a.nod_direct", Domain: "ads.example"}); got != "landing-ai" {
		t.Fatalf("user policy with inherit=false must win over global: got %s", got)
	}
	if got := sim(t, res, SimInput{Identity: "u.usr_b.nod_direct", Domain: "ads.example"}); got != "egress-"+shortHash("203.0.113.9") {
		t.Fatalf("other users unaffected: got %s", got)
	}
}

func TestInvalidReferences(t *testing.T) {
	env := scenarioEnv()
	env.Policies[0].Rules = append(env.Policies[0].Rules,
		rule("rtr_bad", "bad", 3, model.RouteMatch{DomainSuffix: []string{"x.com"}}, model.RouteAction{Type: "outbound", OutboundID: "out_missing"}),
		rule("rtr_bad2", "bad2", 4, model.RouteMatch{IPCIDR: []string{"not-a-cidr"}}, model.RouteAction{Type: "direct"}),
		rule("rtr_asn", "asn", 5, model.RouteMatch{ASN: []int{13335}}, model.RouteAction{Type: "direct"}),
	)
	res := Compile(env)
	if len(res.Issues) != 3 {
		t.Fatalf("expected 3 issues, got %+v", res.Issues)
	}
}

func TestAnalyzeShadowAndConflict(t *testing.T) {
	rules := []model.RoutingRule{
		rule("r1", "google", 1, model.RouteMatch{DomainSuffix: []string{"google.com"}}, model.RouteAction{Type: "direct"}),
		rule("r2", "mail", 2, model.RouteMatch{Domain: []string{"mail.google.com"}}, model.RouteAction{Type: "direct"}),
		rule("r3", "conflict", 3, model.RouteMatch{DomainSuffix: []string{"google.com"}}, model.RouteAction{Type: "block"}),
		rule("r4", "net", 4, model.RouteMatch{IPCIDR: []string{"10.0.0.0/8"}}, model.RouteAction{Type: "direct"}),
		rule("r5", "subnet", 5, model.RouteMatch{IPCIDR: []string{"10.1.0.0/16"}, Port: []string{"443"}}, model.RouteAction{Type: "direct"}),
		rule("r6", "other", 6, model.RouteMatch{DomainSuffix: []string{"example.com"}}, model.RouteAction{Type: "direct"}),
	}
	got := map[string]string{}
	for _, is := range Analyze(rules) {
		got[is.RuleID] = is.Kind
	}
	want := map[string]string{"r2": "shadowed", "r3": "conflict", "r5": "shadowed"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("rule %s: got %q want %q (all: %v)", k, got[k], v, got)
		}
	}
	if _, ok := got["r6"]; ok {
		t.Errorf("r6 must not be flagged")
	}
}

func TestOutboundLoops(t *testing.T) {
	outs := map[string]*model.Outbound{
		"a": {Base: model.Base{ID: "a"}, ViaOutboundID: model.Ptr("b")},
		"b": {Base: model.Base{ID: "b"}, Members: model.J([]string{"c"})},
		"c": {Base: model.Base{ID: "c"}, ViaOutboundID: model.Ptr("a")},
		"d": {Base: model.Base{ID: "d"}},
	}
	if len(DetectOutboundLoops(outs)) == 0 {
		t.Fatal("loop not detected")
	}
	delete(outs, "c")
	if is := DetectOutboundLoops(outs); len(is) != 0 {
		t.Fatalf("false positive: %v", is)
	}
}

// A relay (or forward chain entry) in front of a routed sub-node gives its
// users their own identities; they must still leave through the sub-node's
// exit, as the sub-node's own users do.
func TestRelayOfSubNodeKeepsItsExit(t *testing.T) {
	env := scenarioEnv()
	env.Nodes["nod_relay_fwd"] = &model.Node{Base: model.Base{ID: "nod_relay_fwd"}, Name: "relay of relay", TargetNodeID: model.Ptr("nod_relay")}
	env.Nodes["nod_ai_fwd"] = &model.Node{Base: model.Base{ID: "nod_ai_fwd"}, Name: "relay of ai", TargetNodeID: model.Ptr("nod_ai")}
	env.Nodes["nod_direct_fwd"] = &model.Node{Base: model.Base{ID: "nod_direct_fwd"}, Name: "relay of direct", TargetNodeID: model.Ptr("nod_direct")}
	env.Identities = append(env.Identities,
		IdentityRef{Identity: "u.usr_a.nod_relay_fwd", UserID: "usr_a", NodeID: "nod_relay_fwd", PlanIDs: []string{"pln_1"}},
		IdentityRef{Identity: "u.usr_a.nod_ai_fwd", UserID: "usr_a", NodeID: "nod_ai_fwd", PlanIDs: []string{"pln_1"}},
		IdentityRef{Identity: "u.usr_a.nod_direct_fwd", UserID: "usr_a", NodeID: "nod_direct_fwd", PlanIDs: []string{"pln_1"}})
	res := Compile(env)
	for _, c := range []struct {
		id, domain, want string
	}{
		{"u.usr_a.nod_relay_fwd", "example.com", "landing-us"},
		{"u.usr_a.nod_ai_fwd", "api.openai.com", "landing-ai"},
		{"u.usr_a.nod_ai_fwd", "example.com", "direct"},
		{"u.usr_a.nod_direct_fwd", "example.com", "direct"},
	} {
		if got := sim(t, res, SimInput{Identity: c.id, Domain: c.domain, Port: 443}); got != c.want {
			t.Errorf("%s %s: got %s want %s", c.id, c.domain, got, c.want)
		}
	}
}

// A server rule that sends AI traffic to another server's node, with no user
// condition: it covers every user on the server, through the landing outbound
// that reaches the node's inbound (made when the rule was saved, whichever
// node of that inbound it was first made for); an external node likewise.
func TestServerRuleToNode(t *testing.T) {
	all := map[string]*model.Node{
		"nod_jp":  {Base: model.Base{ID: "nod_jp"}, Name: "jp", ServerID: model.Ptr("srv_jp"), InboundID: model.Ptr("inb_jp")},
		"nod_jp2": {Base: model.Base{ID: "nod_jp2"}, Name: "jp-2", ServerID: model.Ptr("srv_jp"), InboundID: model.Ptr("inb_jp")},
		"nod_ext": {Base: model.Base{ID: "nod_ext"}, Name: "ext", ExternalNodeID: model.Ptr("ext_1")},
	}
	outs := map[string]*model.Outbound{
		"out_glob": {Base: model.Base{ID: "out_glob"}, Tag: "o-glob", Kind: model.OutboundLanding, LandingInboundID: model.Ptr("inb_jp"), Enabled: true},
		"out_jp":   {Base: model.Base{ID: "out_jp"}, Tag: "o-jp", Kind: model.OutboundLanding, ServerID: model.Ptr("srv_1"), NodeID: model.Ptr("nod_jp"), LandingInboundID: model.Ptr("inb_jp"), Enabled: true},
		"out_ext":  {Base: model.Base{ID: "out_ext"}, Tag: "o-ext", Kind: model.OutboundExternal, ServerID: model.Ptr("srv_1"), ExternalNodeID: model.Ptr("ext_1"), Enabled: true},
	}
	pol := Policy{Policy: model.RoutingPolicy{Base: model.Base{ID: "rtp_srv"}, Name: "srv", Scope: model.ScopeServer, ScopeID: model.Ptr("srv_1"), Enabled: true, Inherit: true},
		Rules: []model.RoutingRule{
			rule("rtr_ai", "AI 分流", 1, model.RouteMatch{GeoSite: []string{"openai"}}, model.RouteAction{Type: "node", NodeID: "nod_jp2"}),
			rule("rtr_tv", "流媒体分流", 2, model.RouteMatch{GeoSite: []string{"netflix"}}, model.RouteAction{Type: "node", NodeID: "nod_ext"}),
			rule("rtr_gone", "gone", 3, model.RouteMatch{GeoSite: []string{"x"}}, model.RouteAction{Type: "node", NodeID: "nod_missing"}),
		}}
	env := &Env{ServerID: "srv_1", CoreID: "cor_1", Inbounds: []InboundRef{{ID: "inb_1", Tags: []string{"in-1"}}},
		Identities: []IdentityRef{{Identity: "u.usr_a.nod_1", UserID: "usr_a", NodeID: "nod_1"}, {Identity: "u.usr_b.nod_1", UserID: "usr_b", NodeID: "nod_1"}},
		Nodes:      map[string]*model.Node{}, AllNodes: all, Outbounds: outs, Policies: []Policy{pol}}
	res := Compile(env)
	got := map[string]core.Rule{}
	for _, r := range res.Rules {
		got[r.Name] = r
	}
	ai, ok := got["AI 分流"]
	if !ok || ai.OutboundTag != "o-jp" {
		t.Fatalf("AI rule must use this server's landing outbound to the node's inbound, got %+v", ai)
	}
	if len(ai.Identities) != 0 {
		t.Fatalf("a server rule applies to every user, got identities %v", ai.Identities)
	}
	if tv := got["流媒体分流"]; tv.OutboundTag != "o-ext" {
		t.Fatalf("streaming rule must use the external node's outbound, got %+v", tv)
	}
	if _, ok := got["gone"]; ok {
		t.Fatal("a rule to a node nothing reaches must be left out")
	}
	var reported bool
	for _, is := range res.Issues {
		if is.RuleID == "rtr_gone" {
			reported = true
		}
	}
	if !reported {
		t.Fatal("the unreachable node must be reported")
	}
}

type fakeGeo struct{}

func (fakeGeo) Site(code, d string) (bool, error) { return code == "openai" && d == "chatgpt.com", nil }
func (fakeGeo) IP(code string, ip netip.Addr) (bool, error) {
	return code == "cn" && ip == netip.MustParseAddr("114.114.114.114"), nil
}

// The simulator answers GeoSite / GeoIP conditions with the geo databases.
func TestSimulateGeo(t *testing.T) {
	res := &Result{FinalTag: "direct", Rules: []core.Rule{
		{Name: "ai", Match: model.RouteMatch{GeoSite: []string{"openai"}}, OutboundTag: "us"},
		{Name: "cn", Match: model.RouteMatch{GeoIP: []string{"cn"}}, Block: true},
	}}
	t.Cleanup(func() { GeoLookup = nil })
	GeoLookup = nil
	if got := Simulate(res, nil, SimInput{Domain: "chatgpt.com"}); got.Action != "direct" || !strings.Contains(got.Trace[0].Reason, "could not be evaluated") {
		t.Fatalf("without databases: %+v", got)
	}
	GeoLookup = fakeGeo{}
	if got := Simulate(res, nil, SimInput{Domain: "chatgpt.com"}); got.Action != "us" || !strings.Contains(got.Matched.Reason, "geosite:openai") {
		t.Fatalf("chatgpt.com: %+v", got)
	}
	if got := Simulate(res, nil, SimInput{Domain: "www.bing.com"}); got.Action != "direct" {
		t.Fatalf("bing: %+v", got)
	}
	if got := Simulate(res, nil, SimInput{IP: "114.114.114.114"}); got.Action != "block" {
		t.Fatalf("cn ip: %+v", got)
	}
}

// A rule whose sites partly sit in an earlier, wider list is flagged.
func TestAnalyzeOverlap(t *testing.T) {
	warp := model.RouteAction{Type: "outbound", OutboundID: "warp"}
	node := model.RouteAction{Type: "node", NodeID: "nod_us"}
	rules := []model.RoutingRule{
		rule("r1", "防止送中", 1, model.RouteMatch{GeoSite: []string{"google", "meta"}}, warp),
		rule("r2", "AI", 2, model.RouteMatch{GeoSite: []string{"openai", "google-gemini"}}, node),
		rule("r3", "same exit", 3, model.RouteMatch{GeoSite: []string{"youtube"}}, warp),
		rule("r4", "netflix", 4, model.RouteMatch{GeoSite: []string{"netflix"}}, node),
	}
	got := map[string]string{}
	for _, is := range Analyze(rules) {
		got[is.RuleID] = is.Kind
	}
	if got["r2"] != "overlap" || got["r3"] != "" || got["r4"] != "" {
		t.Fatalf("issues: %v", got)
	}
	// the narrow rule first: nothing to report
	rules[0], rules[1] = rules[1], rules[0]
	for _, is := range Analyze(rules) {
		if is.Kind == "overlap" {
			t.Fatalf("unexpected: %+v", is)
		}
	}
}

func TestAnalyzeNoFalseShadowingOnOrthogonalDestinations(t *testing.T) {
	// Orthogonal rules: domain_suffix: ["google.com"] before geosite: ["cn"], geoip: ["private"], or ip_cidr
	rules := []model.RoutingRule{
		rule("r1", "google", 1, model.RouteMatch{DomainSuffix: []string{"google.com"}}, model.RouteAction{Type: "outbound", OutboundID: "out_ai"}),
		rule("r2", "cn-sites", 2, model.RouteMatch{GeoSite: []string{"cn"}}, model.RouteAction{Type: "direct"}),
		rule("r3", "private-ip", 3, model.RouteMatch{GeoIP: []string{"private"}}, model.RouteAction{Type: "block"}),
		rule("r4", "rfc1918", 4, model.RouteMatch{IPCIDR: []string{"10.0.0.0/8"}}, model.RouteAction{Type: "direct"}),
		rule("r5", "regex", 5, model.RouteMatch{DomainRegex: []string{`^api\.example\.com$`}}, model.RouteAction{Type: "direct"}),
	}
	if issues := Analyze(rules); len(issues) != 0 {
		t.Fatalf("expected 0 false shadowing warnings, got %+v", issues)
	}

	// True shadowing & conflict: identical geosite with same action is shadowed,
	// identical geosite with different action is conflict, and empty match-all rule shadows subsequent rules.
	trueShadow := []model.RoutingRule{
		rule("s1", "cn-first", 1, model.RouteMatch{GeoSite: []string{"cn"}}, model.RouteAction{Type: "direct"}),
		rule("s2", "cn-dup", 2, model.RouteMatch{GeoSite: []string{"CN"}}, model.RouteAction{Type: "direct"}),
		rule("s3", "cn-conflict", 3, model.RouteMatch{GeoSite: []string{"cn"}}, model.RouteAction{Type: "block"}),
		rule("s4", "all", 4, model.RouteMatch{}, model.RouteAction{Type: "direct"}),
		rule("s5", "after-all", 5, model.RouteMatch{GeoIP: []string{"private"}}, model.RouteAction{Type: "block"}),
	}
	got := map[string]string{}
	for _, is := range Analyze(trueShadow) {
		got[is.RuleID] = is.Kind
	}
	if got["s2"] != "shadowed" || got["s3"] != "conflict" || got["s5"] != "shadowed" {
		t.Fatalf("true shadowing/conflict not detected: %v", got)
	}
}

func TestOutboundLoopViaFallbackID(t *testing.T) {
	outs := map[string]*model.Outbound{
		"grp": {Base: model.Base{ID: "grp"}, Kind: model.OutboundGroup, Members: model.J([]string{"m1"}), FallbackID: model.Ptr("fb")},
		"m1":  {Base: model.Base{ID: "m1"}},
		"fb":  {Base: model.Base{ID: "fb"}, ViaOutboundID: model.Ptr("grp")},
	}
	if is := DetectOutboundLoops(outs); len(is) == 0 {
		t.Fatal("expected outbound loop through FallbackID to be detected")
	}
}
