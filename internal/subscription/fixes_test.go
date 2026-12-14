package subscription

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
	"mahiru/pkg/secret"
)

func TestPreviewDoesNotPoisonSurgeManagedConfigOrFlushCache(t *testing.T) {
	s0 := testService(t)
	gin.SetMode(gin.TestMode)
	e := gin.New()
	d := s0.d
	d.Cfg.Subscription.CacheTTL = 5 * time.Minute
	d.Bus = events.New()
	admin := e.Group("/api/v1/admin")
	admin.Use(func(c *gin.Context) {
		c.Set("mahiru.principal", auth.SystemPrincipal)
		c.Next()
	})
	d.Root, d.Public, d.Admin, d.User = e, e.Group("/api/v1"), admin, e.Group("/api/v1/user")
	d.Background = func(func(context.Context)) {}
	s := Register(d)
	db := d.DB

	adm := model.Admin{Username: "boss", Status: "active"}
	db.Create(&adm)
	sub := model.Subscription{OwnerKind: "admin", OwnerID: adm.ID, Name: "ops", CustomDomain: "sub.example.com", Enabled: true}
	db.Create(&sub)
	tok := model.SubscriptionToken{SubscriptionID: sub.ID, Token: secret.String("tok_secret_123"), TokenHash: "hash123"}
	db.Create(&tok)
	db.Create(&model.ExternalNode{
		StableKey: "hk1", Name: "HK1", Protocol: "trojan", Server: "hk1.example.com", Port: 443, Enabled: true,
		Spec: secret.JSON[model.ProxySpec]{V: model.ProxySpec{Protocol: "trojan", Server: "hk1.example.com", Port: 443, Password: "pw", TLS: model.SecuritySpec{Type: "tls", SNI: "hk1.example.com"}}},
	})

	// 1) Tokenless preview first: must NOT cache a ManagedURL-less Surge profile or bump s.gen
	genBefore := s.gen.Load()
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/subscriptions/"+sub.ID+"/preview?format=surge", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", w.Code, w.Body.String())
	}
	if s.gen.Load() != genBefore {
		t.Fatalf("preview must NOT bump global cache generation: before=%d after=%d", genBefore, s.gen.Load())
	}

	// 2) Real user fetch with token `tok` must include #!MANAGED-CONFIG
	outTok, err := s.Render(&sub, "surge", &tok)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(outTok.Body), "#!MANAGED-CONFIG") {
		t.Fatalf("tokenized Surge render lacked #!MANAGED-CONFIG (poisoned by preview!):\n%s", outTok.Body)
	}

	// 3) Preview again after tokenized render: preview must still render fresh without #!MANAGED-CONFIG,
	//    while tokenized cache keeps #!MANAGED-CONFIG
	outPrev, err := s.Render(&sub, "surge", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(outPrev.Body), "#!MANAGED-CONFIG") {
		t.Fatalf("tokenless preview leaked cached #!MANAGED-CONFIG URL:\n%s", outPrev.Body)
	}
	outTok2, err := s.Render(&sub, "surge", &tok)
	if err != nil || !strings.Contains(string(outTok2.Body), "#!MANAGED-CONFIG") {
		t.Fatalf("subsequent tokenized Surge render lost #!MANAGED-CONFIG: %v", err)
	}
}

func TestMatchNodesServerTypesEnabledHealthy(t *testing.T) {
	tTrue, tFalse := true, false
	nodes := []format.Node{
		{Name: "HK-VLESS", ServerID: "srv_hk", Type: model.NodeDirect, Enabled: &tTrue, Health: "healthy", Spec: model.ProxySpec{Protocol: "vless"}},
		{Name: "JP-Trojan", ServerID: "srv_jp", Type: model.NodeRelay, Enabled: &tTrue, Health: "unhealthy", Spec: model.ProxySpec{Protocol: "trojan"}},
		{Name: "US-VMess-Off", ServerID: "srv_us", Type: model.NodeExternal, Enabled: &tFalse, Health: "healthy", Spec: model.ProxySpec{Protocol: "vmess"}},
	}

	if filterEmpty(model.GroupFilter{Healthy: &tTrue}) || filterEmpty(model.GroupFilter{Enabled: &tTrue}) {
		t.Fatal("filterEmpty ignored Enabled/Healthy pointers")
	}
	if got := matchNodes(model.GroupFilter{ServerIDs: []string{"srv_hk"}}, nodes); len(got) != 1 || got[0] != "HK-VLESS" {
		t.Fatalf("ServerIDs filter = %v", got)
	}
	if got := matchNodes(model.GroupFilter{Types: []string{"TROJAN"}}, nodes); len(got) != 1 || got[0] != "JP-Trojan" {
		t.Fatalf("Types protocol case-insensitive filter = %v", got)
	}
	if got := matchNodes(model.GroupFilter{Enabled: &tTrue, Healthy: &tTrue}, nodes); len(got) != 1 || got[0] != "HK-VLESS" {
		t.Fatalf("Enabled+Healthy filter = %v", got)
	}
	if got := matchNodes(model.GroupFilter{Healthy: &tFalse}, nodes); len(got) != 1 || got[0] != "JP-Trojan" {
		t.Fatalf("Healthy=false filter = %v", got)
	}
}

func TestNodeClientChainMaintenanceAndMultiHop(t *testing.T) {
	s := testService(t)
	db := s.d.DB

	adm := model.Admin{Username: "boss", Status: "active"}
	db.Create(&adm)
	sub := model.Subscription{OwnerKind: "admin", OwnerID: adm.ID, Name: "chains", Enabled: true}
	db.Create(&sub)

	mkExt := func(name, host string, maint bool) model.Node {
		en := model.ExternalNode{
			StableKey: name, Name: name, Protocol: "trojan", Server: host, Port: 443, Enabled: true,
			Spec: secret.JSON[model.ProxySpec]{V: model.ProxySpec{Protocol: "trojan", Server: host, Port: 443, Password: "pw", TLS: model.SecuritySpec{Type: "tls", SNI: host}}},
		}
		if err := db.Create(&en).Error; err != nil {
			t.Fatal(err)
		}
		n := model.Node{Name: name, Type: model.NodeExternal, ExternalNodeID: &en.ID, Enabled: true, Visible: true, Maintenance: maint}
		if err := db.Create(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}

	hop1 := mkExt("Hop1", "h1.example.com", false)
	hop2 := mkExt("Hop2", "h2.example.com", false)
	hop3 := mkExt("Hop3", "h3.example.com", false)
	landing := mkExt("Landing", "land.example.com", false)
	maintFront := mkExt("MaintFront", "mf.example.com", true)

	// 1) 3-hop chain: Client -> Hop1 -> Hop2 -> Hop3 -> MultiHopExit
	chainOK := model.Node{
		Name: "MultiHopExit", Type: model.NodeClientChain, TargetNodeID: &landing.ID,
		ClientChain: model.J([]string{hop1.ID, hop2.ID, hop3.ID}), Enabled: true, Visible: true,
	}
	// 2) Chain itself in Maintenance -> must be excluded
	chainMaint := model.Node{
		Name: "MaintChain", Type: model.NodeClientChain, TargetNodeID: &landing.ID,
		ClientChain: model.J([]string{hop1.ID}), Enabled: true, Visible: true, Maintenance: true,
	}
	// 3) Chain using a front node in Maintenance -> must be excluded
	chainBadFront := model.Node{
		Name: "BadFrontChain", Type: model.NodeClientChain, TargetNodeID: &landing.ID,
		ClientChain: model.J([]string{maintFront.ID}), Enabled: true, Visible: true,
	}
	db.Create(&chainOK)
	db.Create(&chainMaint)
	db.Create(&chainBadFront)

	nodes, _, _, err := s.collect(&sub)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]format.Node{}
	for _, n := range nodes {
		byName[n.Name] = n
	}
	if _, exists := byName["MaintChain"]; exists {
		t.Fatal("maintenance NodeClientChain must be excluded")
	}
	if _, exists := byName["BadFrontChain"]; exists {
		t.Fatal("NodeClientChain referencing maintenance front must be excluded")
	}
	exitNode, ok := byName["MultiHopExit"]
	if !ok {
		t.Fatalf("MultiHopExit missing from collected nodes: %+v", nodes)
	}
	// Trace the Dialer chain backwards from MultiHopExit -> Hop3 -> Hop2 -> Hop1 -> ""
	h3, ok := byName[exitNode.Dialer]
	if !ok || h3.Spec.Server != "h3.example.com" {
		t.Fatalf("expected MultiHopExit to dial through Hop3, got dialer=%q (%+v)", exitNode.Dialer, h3)
	}
	h2, ok := byName[h3.Dialer]
	if !ok || h2.Spec.Server != "h2.example.com" {
		t.Fatalf("expected Hop3 hop to dial through Hop2, got dialer=%q (%+v)", h3.Dialer, h2)
	}
	h1, ok := byName[h2.Dialer]
	if !ok || h1.Spec.Server != "h1.example.com" || h1.Dialer != "" {
		t.Fatalf("expected Hop2 hop to dial through direct Hop1, got dialer=%q (%+v)", h2.Dialer, h1)
	}
}
