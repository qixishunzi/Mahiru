package subscription

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

// 编辑配置 / 编辑节点: a subscription starts from what it renders (groups with
// every node become include-all), its groups can be edited, and it renders
// with its own config from then on; new nodes still appear.
func TestSubscriptionOwnConfig(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	s.seedDefaultTemplate()
	a := model.Admin{Username: "boss", Status: "active"}
	db.Create(&a)
	sub := model.Subscription{OwnerKind: "admin", OwnerID: a.ID, Name: "全部", Enabled: true}
	db.Create(&sub)
	ext := func(key, name string) {
		en := model.ExternalNode{StableKey: key, Name: name, Protocol: "trojan", Server: key, Port: 443, Enabled: true, CountryCode: "JP",
			Spec: secret.JSON[model.ProxySpec]{V: model.ProxySpec{Protocol: "trojan", Server: key, Port: 443, Password: "p"}}}
		if err := db.Create(&en).Error; err != nil {
			t.Fatal(err)
		}
	}
	ext("a.example", "东京 A")
	ext("b.example", "东京 B")

	content, own, err := s.SubConfig(&sub)
	if err != nil || own {
		t.Fatalf("start: own=%v err=%v", own, err)
	}
	if strings.Contains(content, "a.example") {
		t.Fatalf("the template must not carry the nodes:\n%s", content)
	}
	groups, nodes, err := s.SubGroups(&sub)
	if err != nil || len(nodes) != 2 || len(groups) == 0 || !groups[0].IncludeAll {
		t.Fatalf("groups %+v nodes %v err %v", groups, nodes, err)
	}
	// keep the first group, add one that only has 东京 B
	edited := []GroupView{groups[0], {Name: "只用 B", Type: "select", Proxies: []string{nodes[1]}}}
	if err := s.SaveSubGroups(&sub, edited, nil); err != nil {
		t.Fatal(err)
	}
	if !s.HasOwnConfig(sub.ID) {
		t.Fatal("no own config saved")
	}
	ext("c.example", "东京 C") // a new node after the edit
	s.gen.Add(1)
	out, err := s.Render(&sub, "mihomo", nil)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Proxies []struct{ Name string } `yaml:"proxies"`
		Groups  []struct {
			Name    string
			Proxies []string
		} `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal(out.Body, &cfg); err != nil {
		t.Fatalf("%v\n%s", err, out.Body)
	}
	if len(cfg.Proxies) != 3 {
		t.Fatalf("want 3 nodes (the new one included), got %d", len(cfg.Proxies))
	}
	var onlyB []string
	for _, g := range cfg.Groups {
		if g.Name == "只用 B" {
			onlyB = g.Proxies
		}
	}
	if len(onlyB) != 1 || !strings.Contains(onlyB[0], "东京 B") {
		t.Fatalf("group 只用 B: %v\n%s", onlyB, out.Body)
	}
	if err := s.ResetSubConfig(&sub); err != nil || s.HasOwnConfig(sub.ID) {
		t.Fatalf("reset: %v", err)
	}
}

// Renaming a group in 编辑节点 also points the rules at the new name.
func TestSubscriptionGroupRenameFollowsRules(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	s.seedDefaultTemplate()
	a := model.Admin{Username: "boss", Status: "active"}
	db.Create(&a)
	sub := model.Subscription{OwnerKind: "admin", OwnerID: a.ID, Name: "全部", Enabled: true}
	db.Create(&sub)
	groups, _, err := s.SubGroups(&sub)
	if err != nil || len(groups) == 0 {
		t.Fatalf("groups %v %v", groups, err)
	}
	k := len(groups) - 1 // 🐟 漏网之鱼: the MATCH rule goes to it
	old := groups[k].Name
	groups[k].Name = "新名字"
	for i := range groups {
		for j, p := range groups[i].Proxies {
			if p == old {
				groups[i].Proxies[j] = "新名字"
			}
		}
	}
	if err := s.SaveSubGroups(&sub, groups, map[string]string{old: "新名字"}); err != nil {
		t.Fatal(err)
	}
	content, _, _ := s.SubConfig(&sub)
	if strings.Contains(content, ","+old) || !strings.Contains(content, ",新名字") {
		t.Fatalf("rules still name %q:\n%s", old, content)
	}
}

// Renaming a url-test group preserves its YAML attributes (url, interval,
// tolerance, filter, exclude-filter, icon, etc.) in place.
func TestSubscriptionGroupRenamePreservesAttributes(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	a := model.Admin{Username: "boss2", Status: "active"}
	db.Create(&a)
	sub := model.Subscription{OwnerKind: "admin", OwnerID: a.ID, Name: "自定", Enabled: true}
	db.Create(&sub)
	en := model.ExternalNode{
		StableKey: "jp1.example", Name: "日本 01", Protocol: "trojan", Server: "jp1.example", Port: 443, Enabled: true, CountryCode: "JP",
		Spec: secret.JSON[model.ProxySpec]{V: model.ProxySpec{Protocol: "trojan", Server: "jp1.example", Port: 443, Password: "p"}},
	}
	if err := db.Create(&en).Error; err != nil {
		t.Fatal(err)
	}

	raw := `proxies: []
proxy-groups:
  - name: 自动测速
    type: url-test
    include-all: true
    url: https://www.gstatic.com/generate_204
    interval: 180
    tolerance: 75
    filter: "(?i)日本|JP"
    exclude-filter: "(?i)倍率"
    icon: https://example.com/jp.png
  - name: 手动选择
    type: select
    proxies:
      - 自动测速
      - DIRECT
rules:
  - MATCH,自动测速
`
	if err := s.SaveSubConfig(&sub, raw); err != nil {
		t.Fatal(err)
	}
	groups, _, err := s.SubGroups(&sub)
	if err != nil || len(groups) != 2 {
		t.Fatalf("SubGroups: %+v err=%v", groups, err)
	}
	groups[0].Name = "日本极速"
	groups[1].Proxies = []string{"日本极速", "DIRECT"}
	if err := s.SaveSubGroups(&sub, groups, map[string]string{"自动测速": "日本极速"}); err != nil {
		t.Fatal(err)
	}

	content, _, err := s.SubConfig(&sub)
	if err != nil {
		t.Fatal(err)
	}
	_, list, err := groupsNode([]byte(content))
	if err != nil || len(list) != 2 {
		t.Fatalf("groupsNode: len=%d err=%v\n%s", len(list), err, content)
	}
	g := list[0]
	if got := mapStr(g, "name"); got != "日本极速" {
		t.Fatalf("name = %q, want 日本极速", got)
	}
	if got := mapStr(g, "type"); got != "url-test" {
		t.Fatalf("type = %q, want url-test", got)
	}
	for k, want := range map[string]string{
		"url":            "https://www.gstatic.com/generate_204",
		"interval":       "180",
		"tolerance":      "75",
		"filter":         "(?i)日本|JP",
		"exclude-filter": "(?i)倍率",
		"icon":           "https://example.com/jp.png",
	} {
		if got := mapStr(g, k); got != want {
			t.Fatalf("attribute %q wiped/changed: got %q, want %q\n%s", k, got, want, content)
		}
	}
	if !strings.Contains(content, "MATCH,日本极速") {
		t.Fatalf("rule target not updated:\n%s", content)
	}
}
