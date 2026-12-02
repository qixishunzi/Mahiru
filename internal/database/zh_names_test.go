package database

import (
	"path/filepath"
	"testing"

	"mahiru/internal/model"
)

// Old English rows read in Chinese after the migration, ids become names, and
// text people typed is left alone.
func TestZhNamesMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(Options{Driver: "sqlite", DSN: filepath.Join(dir, "t.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close() // the temp dir cannot be removed on Windows while the file is open
		}
	})
	if err := db.AutoMigrate(model.All()...); err != nil {
		t.Fatal(err)
	}
	srv := model.Server{Name: "local-1"}
	usr := model.User{Username: "alice"}
	ch := model.ForwardChain{Name: "relay-1 → 1.2.3.4:80"}
	for _, v := range []any{&srv, &usr, &ch} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	rule := model.ForwardRule{ServerID: srv.ID, Name: "chain:" + ch.Name + ":in@local-1", GroupName: "chain:" + ch.Name, ChainID: &ch.ID}
	typed := model.ForwardRule{ServerID: srv.ID, Name: "chain:mine:typed by hand"}
	cert := model.Certificate{Name: "local-1 · 1.2.3.4 (self-signed)"}
	ledger := model.TrafficLedger{Note: "plan Basic 100G assigned (limit 107374182400 bytes)"}
	ledger2 := model.TrafficLedger{Note: "traffic limit -1073741824 bytes refund"}
	ev := model.AlertEvent{Event: "deploy_failed", Subject: "configuration deployment failed on " + srv.ID, Message: "no heartbeat received from local-1"}
	ev2 := model.AlertEvent{Event: "deploy_failed", Message: "xray is not installed (install it from the panel: 服务器 → 内核管理)"}
	ntf := model.InAppNotification{Title: "[CRITICAL] server local-1 is offline", Body: "local-1 is back online"}
	a1 := model.AuditLog{Action: "tasks.create", Summary: "core.restart on " + srv.ID}
	a2 := model.AuditLog{Action: "nodes.share", Summary: "share link for " + usr.ID}
	a3 := model.AuditLog{Action: "servers.update", Summary: "edge under test"} // a server someone named "edge under test"
	a4 := model.AuditLog{Action: "servers.traffic_monitor", Summary: "traffic monitoring on on local-1"}
	rev := model.ConfigRevision{ServerID: srv.ID, Revision: 1, Reason: "chain relay-1 v3"}
	st := model.SpeedtestTask{Name: "tcp_ping test", Kind: "tcp_ping"}
	for _, v := range []any{&rule, &typed, &cert, &ledger, &ledger2, &ev, &ev2, &ntf, &a1, &a2, &a3, &a4, &rev, &st} {
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := zhNames(db); err != nil {
		t.Fatal(err)
	}

	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %q, want %q", what, got, want)
		}
	}
	db.First(&rule, "id = ?", rule.ID)
	check("rule name", rule.Name, "转发链 relay-1 → 1.2.3.4:80 · in@local-1")
	check("rule group", rule.GroupName, "转发链 relay-1 → 1.2.3.4:80")
	db.First(&typed, "id = ?", typed.ID)
	check("typed rule name", typed.Name, "chain:mine:typed by hand")
	db.First(&cert, "id = ?", cert.ID)
	check("certificate", cert.Name, "local-1 · 1.2.3.4（自签名）")
	db.First(&ledger, "id = ?", ledger.ID)
	check("ledger", ledger.Note, "分配套餐 Basic 100G（流量 100 GB）")
	db.First(&ledger2, "id = ?", ledger2.ID)
	check("ledger limit", ledger2.Note, "流量额度 -1 GB refund")
	db.First(&ev, "id = ?", ev.ID)
	check("alert subject", ev.Subject, "服务器 local-1 配置下发失败")
	check("alert message", ev.Message, "没有收到 local-1 的心跳")
	db.First(&ev2, "id = ?", ev2.ID)
	check("alert install message", ev2.Message, "xray 未安装（请在面板 服务器 → 内核管理 中安装）")
	db.First(&ntf, "id = ?", ntf.ID)
	check("notification title", ntf.Title, "[严重] 服务器 local-1 离线")
	check("notification body", ntf.Body, "local-1 重新上线")
	for _, a := range []*model.AuditLog{&a1, &a2, &a3, &a4} {
		db.First(a, "id = ?", a.ID)
	}
	check("task audit", a1.Summary, "local-1 · 重启内核")
	check("share audit", a2.Summary, "为用户 alice 生成分享链接")
	check("typed audit", a3.Summary, "edge under test")
	check("monitor audit", a4.Summary, "开启流量监听：local-1")
	db.First(&rev, "id = ?", rev.ID)
	check("revision reason", rev.Reason, "转发链 relay-1 版本 3")
	db.First(&st, "id = ?", st.ID)
	check("speedtest name", st.Name, "TCP 延迟 测速")

	// running it again changes nothing
	if err := zhNames(db); err != nil {
		t.Fatal(err)
	}
	db.First(&rule, "id = ?", rule.ID)
	check("rule name (again)", rule.Name, "转发链 relay-1 → 1.2.3.4:80 · in@local-1")
}
