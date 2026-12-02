package subscription

import (
	"testing"
	"time"

	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
	"mahiru/pkg/secret"
)

// An administrator's own subscription: named after the admin, unlimited,
// never expiring, with the account's real usage this month.
func TestAdminSubscriptionUserinfo(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	a := model.Admin{Username: "boss", Status: "active"}
	if err := db.Create(&a).Error; err != nil {
		t.Fatal(err)
	}
	sub := model.Subscription{OwnerKind: "admin", OwnerID: a.ID, Name: "家里", Enabled: true}
	if err := db.Create(&sub).Error; err != nil {
		t.Fatal(err)
	}
	if got := s.ProfileName(&sub); got != "boss-家里" {
		t.Fatalf("profile name %q", got)
	}
	if _, _, _, err := s.collect(&sub); err != nil { // creates the admin's user account
		t.Fatal(err)
	}
	var u model.User
	if err := db.Where("admin_id = ?", a.ID).Take(&u).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	db.Create(&model.TrafficLedger{At: now, UserID: u.ID, Kind: model.LedgerUsage, RawUp: 100, RawDown: 900})
	db.Create(&model.TrafficLedger{At: now.AddDate(0, -2, 0), UserID: u.ID, Kind: model.LedgerUsage, RawUp: 5, RawDown: 5})
	_, info, _, err := s.collect(&sub)
	if err != nil {
		t.Fatal(err)
	}
	if info.Upload != 100 || info.Download != 900 {
		t.Fatalf("usage %d/%d, want this month's 100/900", info.Upload, info.Download)
	}
	if info.Total != format.UnlimitedTotal || info.Expire == nil || !info.Expire.Equal(format.NeverExpires) {
		t.Fatalf("total %d expire %v", info.Total, info.Expire)
	}
}

// An administrator's subscription has every external node: those of external
// subscriptions and imported links, but not users' own, and a node wrapping
// an external node does not list it twice.
func TestAdminSubscriptionExternalNodes(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	a := model.Admin{Username: "boss", Status: "active"}
	db.Create(&a)
	sub := model.Subscription{OwnerKind: "admin", OwnerID: a.ID, Name: "全部", Enabled: true}
	db.Create(&sub)
	spec := func(host string) secret.JSON[model.ProxySpec] {
		return secret.JSON[model.ProxySpec]{V: model.ProxySpec{Protocol: "trojan", Server: host, Port: 443, Password: "p"}}
	}
	subID, owner := "esub_1", "usr_someone"
	mk := func(key, name string, sid, uid *string, enabled, missing bool) model.ExternalNode {
		en := model.ExternalNode{StableKey: key, Name: name, Protocol: "trojan", Server: key, Port: 443, Spec: spec(key),
			SubscriptionID: sid, OwnerUserID: uid, Enabled: true, CountryCode: "US"}
		if err := db.Create(&en).Error; err != nil {
			t.Fatal(err)
		}
		db.Model(&en).Updates(map[string]any{"enabled": enabled, "missing": missing})
		return en
	}
	mk("a.example", "外部订阅节点", &subID, nil, true, false)
	mk("b.example", "导入的节点", nil, nil, true, false)
	mk("c.example", "用户自己的", nil, &owner, true, false)
	mk("d.example", "停用的", nil, nil, false, false)
	mk("e.example", "上游已没有", &subID, nil, true, true)
	wrapped := mk("f.example", "已作为节点", nil, nil, true, false)
	n := model.Node{Name: "已作为节点", Type: model.NodeExternal, ExternalNodeID: &wrapped.ID, Enabled: true, Visible: true,
		RatioUpNum: 1, RatioUpDen: 1, RatioDownNum: 1, RatioDownDen: 1}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	nodes, _, _, err := s.collect(&sub)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, fn := range nodes {
		got[fn.Spec.Server]++
	}
	want := map[string]int{"a.example": 1, "b.example": 1, "f.example": 1}
	if len(got) != len(want) {
		t.Fatalf("nodes %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("nodes %v, want %v", got, want)
		}
	}
}
