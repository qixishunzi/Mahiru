package subscription

import (
	"strings"
	"testing"

	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
)

func builtinNodes() []format.Node {
	tr := func(name, server string) format.Node {
		return format.Node{Name: name, Spec: model.ProxySpec{Protocol: "trojan", Server: server, Port: 443, Password: "pw-example-1",
			TLS: model.SecuritySpec{Type: "tls", SNI: server}, UDP: true}}
	}
	ss := func(name, server string) format.Node {
		return format.Node{Name: name, Spec: model.ProxySpec{Protocol: "shadowsocks", Server: server, Port: 8388,
			Method: "aes-128-gcm", Password: "pw-example-2", UDP: true}}
	}
	return []format.Node{
		tr("🇭🇰 香港 01", "hk.example.net"), tr("🇯🇵 日本 01", "jp.example.net"),
		ss("🇺🇸 美国 01", "us.example.net"), ss("🇸🇬 新加坡 01", "sg.example.net"),
	}
}

// Every bundled template renders for every client of its format, with the
// nodes in it.
func TestBuiltinTemplatesRender(t *testing.T) {
	list, err := builtinTemplates()
	if err != nil || len(list) == 0 {
		t.Fatalf("manifest: %v", err)
	}
	for _, b := range list {
		body, err := builtinFS.ReadFile("builtin/" + b.File)
		if err != nil {
			t.Fatalf("%s: %v", b.Key, err)
		}
		if got := format.DetectFileFormat(body); got != b.Format {
			t.Errorf("%s: detected as %q, manifest says %q", b.Key, got, b.Format)
		}
		for _, ff := range FileFormatInfo() {
			if ff.Format != b.Format {
				continue
			}
			for _, client := range ff.Clients {
				out, err := format.GenerateFile(client, body, builtinNodes(), format.Options{})
				if err != nil {
					t.Errorf("%s for %s: %v", b.Key, client, err)
					continue
				}
				text := string(out.Body)
				hits := 0
				for _, n := range builtinNodes() {
					// YAML writes the flag emoji escaped
					_, plain, _ := strings.Cut(n.Name, " ")
					if strings.Contains(text, plain) {
						hits++
					}
				}
				if hits == 0 {
					t.Errorf("%s for %s: no node in the output", b.Key, client)
				}
				if strings.Contains(text, "your-service-provider") || strings.Contains(text, "{all}") ||
					strings.Contains(text, "include-all:") || strings.Contains(text, "__PROXY_NODES__") {
					t.Errorf("%s for %s: template syntax left in the output", b.Key, client)
				}
				if len(out.Warnings) > 0 {
					t.Logf("%s for %s: %v", b.Key, client, out.Warnings)
				}
			}
		}
	}
}

// The default template gets the lines added to builtinRules next to their
// neighbours; an administrator's own lines stay.
func TestMergeRules(t *testing.T) {
	have := []string{"GEOSITE,private,DIRECT", "DOMAIN-SUFFIX,mine.com,DIRECT", "GEOSITE,netflix,TV", "GEOSITE,telegram,IM", "MATCH,Final"}
	want := []string{"GEOSITE,private,DIRECT", "GEOSITE,netflix,TV", "GEOSITE,dazn,TV", "GEOSITE,telegram,IM", "IP-CIDR,91.108.4.0/22,IM,no-resolve", "MATCH,Final"}
	got, changed := mergeRules(have, want)
	exp := []string{"GEOSITE,private,DIRECT", "DOMAIN-SUFFIX,mine.com,DIRECT", "GEOSITE,netflix,TV", "GEOSITE,dazn,TV", "GEOSITE,telegram,IM",
		"IP-CIDR,91.108.4.0/22,IM,no-resolve", "MATCH,Final"}
	if !changed || strings.Join(got, "|") != strings.Join(exp, "|") {
		t.Fatalf("merged:\n%v", got)
	}
	if _, changed := mergeRules(got, want); changed {
		t.Fatal("second merge must change nothing")
	}
	// the shipped rules: everything is placed before MATCH
	full, _ := mergeRules([]string{"GEOSITE,private,DIRECT", "MATCH,🐟 漏网之鱼"}, builtinRules())
	if full[len(full)-1] != "MATCH,🐟 漏网之鱼" || len(full) != len(builtinRules()) {
		t.Fatalf("builtin merge: %d lines, last %q", len(full), full[len(full)-1])
	}
}

// An install seeded with the earlier rules gets the new lines once.
func TestSyncDefaultTemplateRules(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	old := []string{"GEOSITE,private,DIRECT", "GEOSITE,telegram,💬 即时通信", "DOMAIN-SUFFIX,mine.example,DIRECT", "MATCH,🐟 漏网之鱼"}
	tpl := model.SubscriptionTemplate{Name: "默认分流模板", Kind: model.TemplateRules, Client: "any", Scope: "global", Rules: model.J(old)}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatal(err)
	}
	s.syncDefaultTemplateRules()
	var got model.SubscriptionTemplate
	db.Take(&got, "id = ?", tpl.ID)
	joined := strings.Join(got.Rules.V, "\n")
	for _, want := range []string{"GEOSITE,dazn,📺 流媒体", "DOMAIN-SUFFIX,claude.site,🤖 AI 服务", "IP-CIDR,91.108.4.0/22,💬 即时通信,no-resolve",
		"DOMAIN-SUFFIX,mine.example,DIRECT"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q", want)
		}
	}
	// once: a line the administrator removes afterwards does not come back
	db.Model(&got).Update("rules", model.J(old))
	s.syncDefaultTemplateRules()
	db.Take(&got, "id = ?", tpl.ID)
	if len(got.Rules.V) != len(old) {
		t.Fatalf("synced twice: %d lines", len(got.Rules.V))
	}
}
