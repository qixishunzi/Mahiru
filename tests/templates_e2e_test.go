package tests

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

// A user's subscription rendered through the real subscription URL with a
// bundled config file template, a user's own template, and the default.
func TestSubscriptionFileTemplates(t *testing.T) {
	l := newLab(t, 1<<30)
	db := l.p.app.DB

	sub := model.Subscription{OwnerKind: "user", OwnerID: l.user.ID, Name: "default", Enabled: true}
	if err := db.Create(&sub).Error; err != nil {
		t.Fatal(err)
	}
	plain := "tpl-e2e-token-0123456789abcdef"
	sum := sha256.Sum256([]byte(plain))
	tok := model.SubscriptionToken{SubscriptionID: sub.ID, TokenHash: hex.EncodeToString(sum[:]), Token: secret.String(plain)}
	if err := db.Create(&tok).Error; err != nil {
		t.Fatal(err)
	}
	get := func(client string) string {
		t.Helper()
		l.p.app.Bus.Publish("subscription.changed", nil) // drop cached renders
		time.Sleep(50 * time.Millisecond)
		resp, err := http.Get(l.base + "/sub/" + plain + "?format=" + client)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: HTTP %d %s", client, resp.StatusCode, body)
		}
		return string(body)
	}
	groups := func(body string) map[string][]string {
		t.Helper()
		var doc struct {
			Groups []struct {
				Name    string   `yaml:"name"`
				Proxies []string `yaml:"proxies"`
			} `yaml:"proxy-groups"`
		}
		if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
			t.Fatal(err)
		}
		out := map[string][]string{}
		for _, g := range doc.Groups {
			out[g.Name] = g.Proxies
		}
		return out
	}

	// default: the generator's template
	if g := groups(get("mihomo")); g["🚀 节点选择"] == nil {
		t.Fatalf("default template expected: %v", g)
	}

	// the bundled regions template, chosen for Clash clients
	var regions model.SubscriptionTemplate
	if err := db.Where("builtin = ?", "repcz-mihomo-regions").Take(&regions).Error; err != nil {
		t.Fatal("bundled template not seeded: ", err)
	}
	if err := db.Model(&sub).Update("template_ids", model.J(map[string]string{"clash": regions.ID})).Error; err != nil {
		t.Fatal(err)
	}
	g := groups(get("mihomo"))
	if !contains(g["Manual"], "lab") {
		t.Fatalf("the node must be in the Manual group: %v", g)
	}
	// no region matches the node: empty region groups go away (and are
	// pruned from parent groups like Global) so Global falls back to Manual
	// rather than DIRECT or an empty region group
	if _, ok := g["HongKong"]; ok || contains(g["Global"], "HongKong") {
		t.Errorf("HongKong must be gone: %v / %v", g["HongKong"], g["Global"])
	}
	if _, ok := g["Taiwan"]; ok || contains(g["Global"], "Taiwan") {
		t.Errorf("Taiwan must be gone: %v / %v", g["Taiwan"], g["Global"])
	}
	if len(g["Global"]) == 0 || g["Global"][0] == "DIRECT" {
		t.Errorf("Global must not default to DIRECT: %v", g["Global"])
	}
	// sing-box has no choice: still the generator
	var sb map[string]any
	if err := json.Unmarshal([]byte(get("singbox")), &sb); err != nil {
		t.Fatal(err)
	}

	// the user's own template
	own := model.SubscriptionTemplate{Name: "mine", Kind: model.TemplateFile, Format: "clash", Client: "any", Scope: "user",
		ScopeID: &l.user.ID, OwnerUserID: &l.user.ID, Version: 1,
		Content: "proxy-groups:\n  - {name: 我的节点, type: select, include-all: true}\nrules:\n  - MATCH,我的节点\n"}
	if err := db.Create(&own).Error; err != nil {
		t.Fatal(err)
	}
	db.Model(&sub).Update("template_ids", model.J(map[string]string{"clash": own.ID}))
	body := get("clash-verge")
	if g := groups(body); !contains(g["我的节点"], "lab") || len(g) != 1 {
		t.Fatalf("own template: %v\n%s", g, body)
	}
	if !strings.Contains(body, "MATCH,我的节点") {
		t.Error("the template's rules must stay")
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
