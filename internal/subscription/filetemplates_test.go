package subscription

import (
	"path/filepath"
	"testing"

	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/pkg/secret"
)

func testService(t *testing.T) *Service {
	t.Helper()
	kr, _ := secret.NewKeyring(1, map[int][]byte{1: make([]byte, 32)})
	secret.SetDefault(kr)
	dir := t.TempDir()
	db, err := database.Open(database.Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	if err := database.Migrate(db, dir); err != nil {
		t.Fatal(err)
	}
	return &Service{d: &deps.Deps{DB: db, Settings: settings.New(db), Cfg: config.Panel{DataDir: dir}}, cache: map[string]cached{}}
}

const tinyClash = "proxy-groups:\n  - {name: 节点, type: select, include-all: true}\nrules:\n  - MATCH,节点\n"

func TestUserTemplates(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	s.seedBuiltinTemplates()
	s.seedBuiltinTemplates() // once only
	var builtins []model.SubscriptionTemplate
	db.Where("builtin <> ''").Find(&builtins)
	list, _ := builtinTemplates()
	if len(builtins) != len(list) {
		t.Fatalf("%d bundled templates seeded, want %d", len(builtins), len(list))
	}
	for _, b := range builtins {
		if !b.UserVisible || b.IsDefault || b.Kind != model.TemplateFile {
			t.Fatalf("bundled %s: visible=%v default=%v kind=%s", b.Name, b.UserVisible, b.IsDefault, b.Kind)
		}
	}
	// a deleted bundled template does not come back
	db.Delete(&builtins[0])
	s.seedBuiltinTemplates()
	var n int64
	db.Model(&model.SubscriptionTemplate{}).Where("builtin = ?", builtins[0].Builtin).Count(&n)
	if n != 0 {
		t.Fatal("a deleted bundled template was seeded again")
	}

	alice, bob := "usr_alice", "usr_bob"
	subA := model.Subscription{OwnerKind: "user", OwnerID: alice, Name: "a", Enabled: true}
	subB := model.Subscription{OwnerKind: "user", OwnerID: bob, Name: "b", Enabled: true}
	db.Create(&subA)
	db.Create(&subB)

	// alice uploads her own template
	if _, err := s.SaveUserTemplate(alice, "", UserTemplateInput{Name: "坏的", Format: "clash", Content: "proxy-groups: 3"}); err == nil {
		t.Fatal("an invalid template must be refused")
	}
	own, err := s.SaveUserTemplate(alice, "", UserTemplateInput{Name: "我的", Content: tinyClash})
	if err != nil || own.Format != "clash" || !own.Mine {
		t.Fatalf("upload: %+v %v", own, err)
	}
	// bob neither sees nor uses it
	for _, v := range s.UserTemplates(bob) {
		if v.ID == own.ID {
			t.Fatal("bob sees alice's template")
		}
	}
	if _, err := s.UserTemplate(bob, own.ID); err == nil {
		t.Fatal("bob reads alice's template")
	}
	if _, err := s.SaveUserTemplate(bob, own.ID, UserTemplateInput{Name: "x", Content: tinyClash}); err == nil {
		t.Fatal("bob edits alice's template")
	}
	if _, err := s.SetUserSubscriptionTemplates(bob, subB.ID, map[string]string{"clash": own.ID}); err == nil {
		t.Fatal("bob chooses alice's template")
	}
	if _, err := s.SetUserSubscriptionTemplates(bob, subA.ID, map[string]string{}); err == nil {
		t.Fatal("bob changes alice's subscription")
	}
	// a template not offered to users cannot be chosen; a wrong format neither
	hidden := model.SubscriptionTemplate{Name: "后台", Kind: model.TemplateFile, Format: "clash", Client: "any", Scope: "global", Content: tinyClash}
	db.Create(&hidden)
	if _, err := s.SetUserSubscriptionTemplates(alice, subA.ID, map[string]string{"clash": hidden.ID}); err == nil {
		t.Fatal("a hidden template was chosen")
	}
	if _, err := s.SetUserSubscriptionTemplates(alice, subA.ID, map[string]string{"singbox": own.ID}); err == nil {
		t.Fatal("a clash template was chosen for sing-box")
	}
	if _, err := s.SetUserSubscriptionTemplates(alice, subA.ID, map[string]string{"clash": own.ID}); err != nil {
		t.Fatal(err)
	}
	db.Where("id = ?", subA.ID).Take(&subA)
	if got := s.resolveTemplate(&subA, "clash-verge", planTemplates{}); got == nil || got.ID != own.ID {
		t.Fatalf("alice's choice: %+v", got)
	}
	// bob's subscription pointing at alice's template (e.g. set by hand) ignores it
	db.Model(&subB).Update("template_ids", model.J(map[string]string{"clash": own.ID}))
	db.Where("id = ?", subB.ID).Take(&subB)
	if got := s.resolveTemplate(&subB, "mihomo", planTemplates{}); got != nil && got.ID == own.ID {
		t.Fatal("bob's subscription used alice's template")
	}

	// limits
	for i := 1; i < MaxUserTemplates; i++ {
		if _, err := s.SaveUserTemplate(alice, "", UserTemplateInput{Name: "t", Content: tinyClash}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SaveUserTemplate(alice, "", UserTemplateInput{Name: "t", Content: tinyClash}); err == nil {
		t.Fatalf("more than %d templates", MaxUserTemplates)
	}

	// deleting forgets the choice
	if err := s.DeleteUserTemplate(alice, own.ID); err != nil {
		t.Fatal(err)
	}
	db.Where("id = ?", subA.ID).Take(&subA)
	if subA.TemplateIDs.V["clash"] != "" {
		t.Fatal("a deleted template stays chosen")
	}
}

func TestTemplateResolution(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	rules := model.SubscriptionTemplate{Name: "规则", Kind: model.TemplateRules, Client: "any", Scope: "global", IsDefault: true}
	fileDefault := model.SubscriptionTemplate{Name: "默认 clash", Kind: model.TemplateFile, Format: "clash", Client: "any", Scope: "global", IsDefault: true, Content: tinyClash}
	chosen := model.SubscriptionTemplate{Name: "选择的 clash", Kind: model.TemplateFile, Format: "clash", Client: "any", Scope: "global", Content: tinyClash}
	for _, x := range []*model.SubscriptionTemplate{&rules, &fileDefault, &chosen} {
		if err := db.Create(x).Error; err != nil {
			t.Fatal(err)
		}
	}
	sub := &model.Subscription{OwnerKind: "user", OwnerID: "usr_x", Enabled: true}
	pick := func(client string, p planTemplates) string {
		if got := s.resolveTemplate(sub, client, p); got != nil {
			return got.Name
		}
		return ""
	}
	if got := pick("mihomo", planTemplates{}); got != "默认 clash" {
		t.Errorf("Clash clients get the clash default: %s", got)
	}
	if got := pick("singbox", planTemplates{}); got != "规则" {
		t.Errorf("sing-box falls back to the generator default: %s", got)
	}
	if got := pick("v2rayn", planTemplates{}); got != "规则" {
		t.Errorf("node lists use the generator default: %s", got)
	}
	sub.TemplateIDs = model.J(map[string]string{"clash": chosen.ID})
	if got := pick("stash", planTemplates{}); got != "选择的 clash" {
		t.Errorf("the subscription's choice wins over the default: %s", got)
	}
	if got := pick("singbox", planTemplates{}); got != "规则" {
		t.Errorf("a clash choice does not apply to sing-box: %s", got)
	}
	sub.TemplateIDs = model.J(map[string]string(nil))
	// one default per format
	other := model.SubscriptionTemplate{Name: "另一个", Kind: model.TemplateFile, Format: "clash", Client: "any", Scope: "global", IsDefault: true, Content: tinyClash}
	db.Create(&other)
	if err := oneDefault(db, &other); err != nil {
		t.Fatal(err)
	}
	db.Where("id = ?", fileDefault.ID).Take(&fileDefault)
	db.Where("id = ?", rules.ID).Take(&rules)
	if fileDefault.IsDefault || !rules.IsDefault {
		t.Errorf("a new clash default replaces only the old clash default: clash=%v rules=%v", fileDefault.IsDefault, rules.IsDefault)
	}
}

func TestUserSubscriptions(t *testing.T) {
	s := testService(t)
	db := s.d.DB
	offered := model.SubscriptionTemplate{Name: "开放", Kind: model.TemplateFile, Format: "clash", Client: "any", Scope: "global", UserVisible: true, Content: tinyClash}
	hidden := model.SubscriptionTemplate{Name: "后台", Kind: model.TemplateFile, Format: "clash", Client: "any", Scope: "global", Content: tinyClash}
	db.Create(&offered)
	db.Create(&hidden)
	uid := "usr_carol"

	if _, err := s.CreateUserSubscription(uid, "手机", map[string]string{"clash": hidden.ID}); err == nil {
		t.Fatal("a template not offered to users was chosen")
	}
	phone, err := s.CreateUserSubscription(uid, "手机", map[string]string{"clash": offered.ID, "singbox": ""})
	if err != nil {
		t.Fatal(err)
	}
	if got := phone.TemplateIDs.V; len(got) != 1 || got["clash"] != offered.ID {
		t.Fatalf("choice: %v", got)
	}
	var tok int64
	db.Model(&model.SubscriptionToken{}).Where("subscription_id = ?", phone.ID).Count(&tok)
	if tok != 1 {
		t.Fatal("a new subscription gets its own link")
	}
	if err := s.RenameUserSubscription("usr_other", phone.ID, "x"); err == nil {
		t.Fatal("someone else renamed it")
	}
	if err := s.RenameUserSubscription(uid, phone.ID, "电脑"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUserSubscription(uid, phone.ID); err == nil {
		t.Fatal("the last subscription must stay")
	}
	second, err := s.CreateUserSubscription(uid, "平板", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUserSubscription("usr_other", second.ID); err == nil {
		t.Fatal("someone else deleted it")
	}
	if err := s.DeleteUserSubscription(uid, second.ID); err != nil {
		t.Fatal(err)
	}
	db.Model(&model.SubscriptionToken{}).Where("subscription_id = ?", second.ID).Count(&tok)
	if tok != 0 {
		t.Fatal("a deleted subscription's link must stop working")
	}
	for i := 1; i < MaxUserSubscriptions; i++ {
		if _, err := s.CreateUserSubscription(uid, "s", nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateUserSubscription(uid, "s", nil); err == nil {
		t.Fatalf("more than %d subscriptions", MaxUserSubscriptions)
	}
}

func TestFullContentTemplateLoops(t *testing.T) {
	for _, src := range []string{
		"{{range 100000000000}}{{end}}",
		"{{$n := 99999999}}{{range $i := .Nodes}}{{$n}}{{end}}",
	} {
		if _, err := newTemplate(src); err == nil {
			t.Errorf("accepted: %s", src)
		}
	}
	if _, err := newTemplate("{{range .Nodes}}{{.Name}}{{end}}{{len .Nodes}}"); err != nil {
		t.Fatalf("a normal template was refused: %v", err)
	}
}
