package node

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/desired"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

func TestImportedLanding(t *testing.T) {
	db := presentDB(t)
	create := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	srv := model.Server{Name: "Entry", PublicIPv4: "198.51.100.7", Capabilities: model.J(model.ServerCapabilities{Cores: map[string]model.CoreCapability{"xray": {Installed: true}}})}
	create(&srv)
	ci := model.CoreInstance{ServerID: srv.ID, Name: "x", Kind: "xray", APIPort: 10085, Enabled: true}
	create(&ci)
	ib := model.Inbound{ServerID: srv.ID, CoreInstanceID: ci.ID, Name: "entry", Tag: "in-entry", Protocol: "vless", Port: 443, Enabled: true,
		Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{})}
	create(&ib)
	parent := model.Node{Name: "Entry", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ib.ID, Enabled: true, Visible: true}
	create(&parent)
	other := model.Server{Name: "Other", PublicIPv4: "198.51.100.8"}
	create(&other)
	remote := model.Inbound{ServerID: other.ID, Tag: "in-remote", Protocol: "vless", Port: 8443}
	create(&remote)
	managed := model.Node{Name: "Managed", Type: model.NodeDirect, ServerID: &other.ID, InboundID: &remote.ID}
	create(&managed)
	sub := model.ExternalSubscription{Name: "Provider", URL: secret.String("https://example.org/private-url")}
	create(&sub)
	add := func(name string, subscription, owner *string, missing bool) model.ExternalNode {
		n := model.ExternalNode{Name: name, StableKey: name, SubscriptionID: subscription, OwnerUserID: owner, Missing: missing,
			Protocol: "trojan", Server: "exit.example.org", Port: 443, Enabled: true}
		n.Spec.V = model.ProxySpec{Protocol: n.Protocol, Server: n.Server, Port: n.Port, Password: "private-password", TLS: model.SecuritySpec{Type: "tls"}}
		create(&n)
		return n
	}
	ext := add("Tokyo", &sub.ID, nil, false)
	manual := add("Manual", nil, nil, false)
	private := add("Private", nil, model.Ptr("usr_other"), false)
	gone := add("Missing", &sub.ID, nil, true)
	off := add("Disabled", &sub.ID, nil, false)
	if err := db.Model(&off).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	b := desired.New(db, settings.New(db))
	t.Cleanup(b.Close)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	principal := &auth.Principal{Kind: auth.KindAdmin, ID: "adm_test"}
	r.Use(func(c *gin.Context) { c.Set("mahiru.principal", principal) })
	Register(&deps.Deps{DB: db, Admin: r.Group("/admin"), Desired: b})
	request := func(scope string, status int, ids ...string) []byte {
		t.Helper()
		path := "/admin/nodes/" + parent.ID
		req := httptest.NewRequest(http.MethodGet, path+"/landing-options", nil)
		if scope != "" {
			payload, err := json.Marshal(exitsInput{Scope: scope, LandingNodeIDs: ids})
			if err != nil {
				t.Fatal(err)
			}
			req = httptest.NewRequest(http.MethodPost, path+"/exits", bytes.NewReader(payload))
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if strings.Contains(w.Body.String(), "private-") || strings.Contains(w.Body.String(), "stable_key") {
			t.Fatal("unexpected sensitive fields in response")
		}
		if w.Code != status {
			t.Fatalf("%s: status %d, want %d: %s", req.URL.Path, w.Code, status, w.Body.String())
		}
		return w.Body.Bytes()
	}
	principal.Perms = auth.NewPermSet([]string{"nodes:write", "external:read"})
	request("", 403)
	request("node", 403, ext.ID)
	principal.Perms = auth.NewPermSet([]string{"nodes:write", "outbounds:write"})
	if body := request("", 200); bytes.Contains(body, []byte("exn_")) || !bytes.Contains(body, []byte(managed.ID)) {
		t.Fatal("restricted picker must only return managed nodes")
	}
	request("node", 403, ext.ID)
	principal.Perms = auth.NewPermSet([]string{"nodes:write", "outbounds:write", "external:read"})
	var opts struct{ Data []landingOption }
	if err := json.Unmarshal(request("", 200), &opts); err != nil {
		t.Fatal(err)
	}
	got := map[string]landingOption{}
	for _, option := range opts.Data {
		got[option.ID] = option
	}
	if len(got) != 3 || got[managed.ID].Name != managed.Name || !got[manual.ID].External || got[ext.ID].Subscription != sub.Name || got[ext.ID].Protocol != ext.Protocol {
		t.Fatalf("unexpected landing options: %+v", got)
	}
	for _, bad := range []string{off.ID, gone.ID, private.ID, "exn_unknown", parent.ID} {
		request("sub", 400, manual.ID, bad)
	}
	request("node", 400, ext.ID, manual.ID)
	request("sub", 400, ext.ID, ext.ID)
	var count int64
	if err := db.Model(&model.Outbound{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("failed selections left %d outbounds: %v", count, err)
	}
	request("node", 200, ext.ID)
	var o model.Outbound
	if err := db.Where("external_node_id = ?", ext.ID).Take(&o).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&parent, "id = ?", parent.ID).Error; err != nil || model.Deref(parent.OutboundID) != o.ID ||
		o.Kind != model.OutboundExternal || model.Deref(o.ServerID) != srv.ID || !o.Enabled || o.Proxy.V.Password != "" {
		t.Fatal("whole node should reference a server-scoped external outbound")
	}
	user := model.User{Username: "u", Status: model.StatusActive, RatioNum: 1, RatioDen: 1}
	create(&user)
	exp := time.Now().Add(time.Hour)
	create(&model.UserEntitlement{UserID: user.ID, PlanID: "pln", TrafficLimit: 1 << 30, StartsAt: time.Now().Add(-time.Hour), ExpiresAt: &exp,
		Status: model.EntActive, Snapshot: model.J(model.PlanSnapshot{NodeIDs: []string{parent.ID}, RatioNum: 1, RatioDen: 1})})
	checkConfig := func(host string) {
		t.Helper()
		bundle, _, err := b.Build(t.Context(), srv.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(bundle.Cores) != 1 || !strings.Contains(string(bundle.Cores[0].Config), host) || strings.Count(string(bundle.Cores[0].Config), o.Tag) < 2 {
			t.Fatal("expected an Xray outbound and a rule directing traffic to it")
		}
	}
	checkConfig(ext.Server)
	ext.Spec.V.Server = "updated.example.org"
	if err := db.Model(&ext).Update("spec", ext.Spec).Error; err != nil {
		t.Fatal(err)
	}
	checkConfig(ext.Spec.V.Server)
	var result struct{ Data struct{ Nodes []model.Node } }
	if err := json.Unmarshal(request("sub", 201, ext.ID, managed.ID, manual.ID), &result); err != nil {
		t.Fatal(err)
	}
	children := result.Data.Nodes
	if len(children) != 3 || model.Deref(children[0].OutboundID) != o.ID || children[0].Name != "Entry → Tokyo" ||
		children[1].Name != "Entry → Managed" || children[2].Name != "Entry → Manual" {
		t.Fatal("mixed selection should preserve order and reuse the external outbound")
	}
}
