package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/qixishunzi/Mahiru-Agent/agentproto"
	"mahiru/internal/agenthub"
	"mahiru/internal/auth"
	"mahiru/internal/config"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/events"
	"mahiru/internal/model"
	"mahiru/internal/settings"
	"mahiru/internal/version"
	"mahiru/pkg/secret"
)

// testApp is the update module mounted on a gin engine; requests run as
// principal (nil = anonymous).
type testApp struct {
	d         *deps.Deps
	e         *gin.Engine
	principal *auth.Principal
	stateDir  string
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	gin.SetMode(gin.TestMode)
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
	cfg := config.Default()
	cfg.DataDir = filepath.Join(dir, "data")
	cfg.Agent.BinaryDir = filepath.Join(dir, "bin")
	for _, p := range []string{cfg.DataDir, filepath.Join(cfg.DataDir, "update"), cfg.Agent.BinaryDir} {
		if err := os.MkdirAll(p, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	// the updater's directory belongs to root on a real server
	a := &testApp{stateDir: filepath.Join(dir, "state")}
	t.Setenv("MAHIRU_UPDATE_STATE_DIR", a.stateDir)
	if err := os.MkdirAll(a.stateDir, 0o750); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	a.e = gin.New()
	admin := a.e.Group("/api/v1/admin", func(c *gin.Context) {
		if a.principal == nil {
			c.AbortWithStatus(401)
			return
		}
		auth.SetPrincipal(c, a.principal)
		c.Next()
	})
	a.d = &deps.Deps{Cfg: cfg, DB: db, Bus: bus, Auth: auth.NewService(db, 0, 0), Settings: settings.New(db),
		Hub: agenthub.New(db, bus), Admin: admin, Root: a.e}
	Register(a.d)
	a.principal = &auth.Principal{Kind: auth.KindAdmin, ID: "adm_root", Name: "root", Perms: auth.NewPermSet([]string{"*"})}
	return a
}

func (a *testApp) do(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, "/api/v1/admin"+path, nil)
	} else {
		r = httptest.NewRequest(method, "/api/v1/admin"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	a.e.ServeHTTP(w, r)
	var out map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
	}
	return w.Code, out
}

func (a *testApp) writeState(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(a.stateDir, name), []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}

func (a *testApp) requestPath() string { return filepath.Join(a.d.Cfg.DataDir, "update", "request") }

func errCode(out map[string]any) string {
	e, _ := out["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func sum(b string) string {
	h := sha256.Sum256([]byte(b))
	return hex.EncodeToString(h[:])
}

// The state directory comes from MAHIRU_UPDATE_STATE_DIR, or sits next to
// the data directory.
func TestStateDir(t *testing.T) {
	m := &module{d: &deps.Deps{Cfg: config.Panel{DataDir: "/var/lib/mahiru/"}}}
	t.Setenv("MAHIRU_UPDATE_STATE_DIR", "")
	if got, want := m.stateDir(), filepath.Clean("/var/lib/mahiru")+"-update"; got != want {
		t.Fatalf("default %q, want %q", got, want)
	}
	t.Setenv("MAHIRU_UPDATE_STATE_DIR", "/srv/upd")
	if got := m.stateDir(); got != "/srv/upd" {
		t.Fatalf("override %q", got)
	}
}

// What the updater left on disk, as the panel reads it.
func TestUpdaterStates(t *testing.T) {
	a := newTestApp(t)
	m := &module{d: a.d}
	if st := m.updater(); st != (updaterState{}) {
		t.Fatalf("nothing installed: %+v", st)
	}
	a.writeState(t, ".enabled", "")
	a.writeState(t, "status", "failed\n")
	a.writeState(t, "log", "\x1b[1;31m✗ download failed\x1b[0m\nrolled back\n")
	if st := m.updater(); !st.Installed || st.Pending || st.Status != "failed" || st.Log != "✗ download failed\nrolled back\n" {
		t.Fatalf("failed run: %+v", st)
	}
	// a new request is queued: the log on disk is the previous run's
	if err := os.WriteFile(a.requestPath(), []byte("latest\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if st := m.updater(); !st.Pending || st.Status != "queued" || st.Log != "" {
		t.Fatalf("queued: %+v", st)
	}
	// the updater picked it up (it removes the request when it finishes)
	a.writeState(t, "status", "running\n")
	a.writeState(t, "log", "backing up the database\n")
	if st := m.updater(); !st.Pending || st.Status != "running" || st.Log != "backing up the database\n" {
		t.Fatalf("running: %+v", st)
	}
	os.Remove(a.requestPath())
	a.writeState(t, "status", "ok\n")
	if st := m.updater(); st.Pending || st.Status != "ok" {
		t.Fatalf("done: %+v", st)
	}
	// only the last 64 KiB of a long log
	a.writeState(t, "log", "HEAD"+strings.Repeat("x", 70<<10)+"TAIL")
	if st := m.updater(); len(st.Log) != 64<<10 || strings.HasPrefix(st.Log, "HEAD") || !strings.HasSuffix(st.Log, "TAIL") {
		t.Fatalf("log tail: %d bytes", len(st.Log))
	}
}

func TestPanelStatusEndpoint(t *testing.T) {
	a := newTestApp(t)
	f := newFakeGitHub(t)
	a.writeState(t, ".enabled", "")
	a.writeState(t, "status", "ok\n")
	a.writeState(t, "log", "done\n")
	old := version.Version
	t.Cleanup(func() { version.Version = old })

	version.Version = "v1.0.0"
	code, out := a.do(t, "GET", "/updates/panel", "")
	data, _ := out["data"].(map[string]any)
	latest, _ := data["latest"].(map[string]any)
	upd, _ := data["updater"].(map[string]any)
	if code != 200 || data["current"] != "v1.0.0" || data["available"] != true || latest["version"] != "v1.2.3" ||
		latest["notes"] != "notes" || data["check_error"] != nil {
		t.Fatalf("%d %v", code, out)
	}
	if upd["installed"] != true || upd["pending"] != false || upd["status"] != "ok" || upd["log"] != "done\n" {
		t.Fatalf("updater %v", upd)
	}

	version.Version = "v1.2.3"
	if _, out := a.do(t, "GET", "/updates/panel", ""); out["data"].(map[string]any)["available"] != false {
		t.Fatalf("current release: %v", out)
	}
	version.Version = "dev" // development builds never offer an update
	if _, out := a.do(t, "GET", "/updates/panel", ""); out["data"].(map[string]any)["available"] != false {
		t.Fatalf("dev build: %v", out)
	}
	version.Version = "docker" // docker tag builds never claim an update is permanently available
	if _, out := a.do(t, "GET", "/updates/panel", ""); out["data"].(map[string]any)["available"] != false {
		t.Fatalf("docker build: %v", out)
	}
	version.Version = "v2.0.0" // newer running release than latest does not report available=true
	if _, out := a.do(t, "GET", "/updates/panel", ""); out["data"].(map[string]any)["available"] != false {
		t.Fatalf("ahead release: %v", out)
	}
	if f.count() != 1 {
		t.Fatalf("answers come from the cache: %d requests", f.count())
	}

	// refresh=1 asks GitHub again; a failure is reported, not hidden
	f.set(500, "")
	code, out = a.do(t, "GET", "/updates/panel?refresh=1", "")
	data, _ = out["data"].(map[string]any)
	if code != 200 || data["check_error"] != "GitHub answered HTTP 500" || data["latest"] != nil || data["available"] != nil || f.count() != 2 {
		t.Fatalf("%d %v, %d requests", code, out, f.count())
	}
}

func TestPanelUpdateEndpoint(t *testing.T) {
	a := newTestApp(t)
	code, out := a.do(t, "POST", "/updates/panel", `{}`)
	if code != 400 || errCode(out) != "bad_request" {
		t.Fatalf("no updater: %d %v", code, out)
	}
	a.writeState(t, ".enabled", "")
	a.writeState(t, "status", "failed\n") // a failed earlier run does not block a new one
	a.writeState(t, "log", "old log\n")
	// Even if <DataDir>/update/ directory does not exist yet, panelUpdate must MkdirAll it!
	_ = os.RemoveAll(filepath.Join(a.d.Cfg.DataDir, "update"))
	code, out = a.do(t, "POST", "/updates/panel", `{"version":" v1.2.3 "}`)
	data, _ := out["data"].(map[string]any)
	if code != http.StatusAccepted || data["pending"] != true || data["status"] != "queued" || data["log"] != "" {
		t.Fatalf("%d %v", code, out)
	}
	if b, _ := os.ReadFile(a.requestPath()); string(b) != "v1.2.3\n" {
		t.Fatalf("request %q", b)
	}
	if _, err := os.Stat(filepath.Join(a.d.Cfg.DataDir, "update", ".request.tmp")); !os.IsNotExist(err) {
		t.Fatal("the temporary file is renamed into place")
	}
	var logs []model.AuditLog
	a.d.DB.Where("action = ?", "updates.panel").Find(&logs)
	if len(logs) != 1 || logs[0].Summary != "在线更新面板到 v1.2.3" || logs[0].Result != "ok" {
		t.Fatalf("audit %+v", logs)
	}

	// already queued
	if code, out := a.do(t, "POST", "/updates/panel", `{"target":"agent"}`); code != 409 || errCode(out) != "conflict" {
		t.Fatalf("queued: %d %v", code, out)
	}
	// running (the updater has taken the request already)
	os.Remove(a.requestPath())
	a.writeState(t, "status", "running\n")
	if code, out := a.do(t, "POST", "/updates/panel", `{}`); code != 409 || errCode(out) != "conflict" {
		t.Fatalf("running: %d %v", code, out)
	}
	if _, err := os.Stat(a.requestPath()); !os.IsNotExist(err) {
		t.Fatal("a refused update writes no request")
	}
	a.writeState(t, "status", "ok\n")
	if code, _ := a.do(t, "POST", "/updates/panel", `{"version":"latest; reboot"}`); code != 400 {
		t.Fatalf("bad version: %d", code)
	}
	if code, _ := a.do(t, "POST", "/updates/panel", `not json`); code != 400 {
		t.Fatalf("bad body: %d", code)
	}
	if code, _ := a.do(t, "POST", "/updates/panel", `{"target":"agent"}`); code != http.StatusAccepted {
		t.Fatalf("agent: %d", code)
	}
	if b, _ := os.ReadFile(a.requestPath()); string(b) != "agent\n" {
		t.Fatalf("request %q", b)
	}
}

// Reading needs updates:read, starting anything needs updates:write.
func TestUpdateRoutesRBAC(t *testing.T) {
	a := newTestApp(t)
	a.writeState(t, ".enabled", "")
	a.principal = nil
	if code, _ := a.do(t, "GET", "/updates", ""); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	a.principal = &auth.Principal{Kind: auth.KindAdmin, ID: "adm_ro", Perms: auth.NewPermSet([]string{"updates:read"})}
	if code, _ := a.do(t, "GET", "/updates", ""); code != 200 {
		t.Fatalf("read: %d", code)
	}
	for _, p := range []string{"/updates/agents", "/updates/panel"} {
		if code, out := a.do(t, "POST", p, `{}`); code != 403 || errCode(out) != "forbidden" {
			t.Fatalf("POST %s without updates:write: %d %v", p, code, out)
		}
	}
	if _, err := os.Stat(a.requestPath()); !os.IsNotExist(err) {
		t.Fatal("no request without permission")
	}
	a.principal = &auth.Principal{Kind: auth.KindAdmin, ID: "adm_x", Perms: auth.NewPermSet([]string{"servers:write"})}
	if code, _ := a.do(t, "GET", "/updates/panel", ""); code != 403 {
		t.Fatalf("panel status without updates:read: %d", code)
	}
}

func TestStatusEndpoint(t *testing.T) {
	a := newTestApp(t)
	bin := a.d.Cfg.Agent.BinaryDir
	os.WriteFile(filepath.Join(bin, "mahiru-agent-linux-amd64"), []byte("amd64 agent"), 0o640)
	os.WriteFile(filepath.Join(bin, "VERSION"), []byte("v0.3.0\n"), 0o640)
	srv := model.Server{Name: "tokyo", Status: "online", AgentVersion: "v0.2.0",
		Capabilities: model.J(model.ServerCapabilities{Cores: map[string]model.CoreCapability{"xray": {Installed: true, Version: "25.1.1"}}})}
	if err := a.d.DB.Create(&srv).Error; err != nil {
		t.Fatal(err)
	}
	code, out := a.do(t, "GET", "/updates", "")
	data, _ := out["data"].(map[string]any)
	bins, _ := data["agent_binaries"].(map[string]any)
	rows, _ := data["servers"].([]any)
	if code != 200 || data["agent_bundle"] != "v0.3.0" || len(bins) != 1 || bins["amd64"] != sum("amd64 agent") || len(rows) != 1 {
		t.Fatalf("%d %v", code, out)
	}
	row := rows[0].(map[string]any)
	if row["server_id"] != srv.ID || row["name"] != "tokyo" || row["agent_version"] != "v0.2.0" || row["xray"] != "25.1.1" {
		t.Fatalf("row %v", row)
	}
	panel, _ := data["panel"].(map[string]any)
	if panel["current"] != version.Version {
		t.Fatalf("panel %v", panel)
	}
}

func TestUpgradeAgents(t *testing.T) {
	a := newTestApp(t)
	bin := a.d.Cfg.Agent.BinaryDir
	db := a.d.DB

	// nothing to install yet
	if code, out := a.do(t, "POST", "/updates/agents", `{"server_ids":[]}`); code != 400 || !strings.Contains(out["error"].(map[string]any)["message"].(string), "no agent binaries") {
		t.Fatalf("no binaries: %d %v", code, out)
	}
	os.WriteFile(filepath.Join(bin, "mahiru-agent-linux-amd64"), []byte("amd64 agent"), 0o640)
	os.WriteFile(filepath.Join(bin, "mahiru-agent-linux-arm64"), []byte("arm64 agent"), 0o640)
	os.WriteFile(filepath.Join(bin, "VERSION"), []byte("v0.3.0\n"), 0o640)
	if code, out := a.do(t, "POST", "/updates/agents", `{"server_ids":[]}`); code != 400 || !strings.Contains(out["error"].(map[string]any)["message"].(string), "public URL") {
		t.Fatalf("no public URL: %d %v", code, out)
	}
	site := a.d.Settings.Site()
	site.PublicURL = "https://panel.example/"
	if err := a.d.Settings.SetSite(site); err != nil {
		t.Fatal(err)
	}

	// Empty server_ids (after binaries + public URL exist) must be rejected with 400!
	if code, out := a.do(t, "POST", "/updates/agents", `{"server_ids":[]}`); code != 400 || errCode(out) != "validation_failed" {
		t.Fatalf("empty server_ids: %d %v", code, out)
	}

	servers := []*model.Server{{Name: "a", Arch: "amd64"}, {Name: "b", Arch: "arm64"}, {Name: "c"}, {Name: "d", Arch: "riscv64"}}
	for _, s := range servers {
		if err := db.Create(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Duplicate server_ids are deduplicated cleanly
	body, _ := json.Marshal(map[string]any{"server_ids": []string{servers[0].ID, servers[0].ID, servers[1].ID, servers[2].ID}, "parallel": 2})
	code, out := a.do(t, "POST", "/updates/agents", string(body))
	if code != 201 {
		t.Fatalf("%d %v", code, out)
	}
	raw, _ := json.Marshal(out["data"])
	var tasks []model.AgentTask
	if err := json.Unmarshal(raw, &tasks); err != nil || len(tasks) != 3 {
		t.Fatalf("%v %s", err, raw)
	}
	wantArch := []string{"amd64", "arm64", "amd64"} // no arch reported: amd64
	for i, tk := range tasks {
		p := tk.Params.V
		if tk.ServerID != servers[i].ID || tk.Kind != agentproto.TaskAgentUpgrade || tk.Status != model.TaskQueued ||
			tk.TimeoutSec != 900 || tk.MaxAttempts != 2 || tk.CreatedBy != "adm_root" {
			t.Fatalf("task %d: %+v", i, tk)
		}
		if p["url"] != "https://panel.example/api/agent/v1/download/mahiru-agent-linux-"+wantArch[i] ||
			p["sha256"] != sum(wantArch[i]+" agent") || p["version"] != "v0.3.0" {
			t.Fatalf("task %d params %v", i, p)
		}
	}
	// two at a time: the third waits for the first
	if len(tasks[0].DependsOn.V) != 0 || len(tasks[1].DependsOn.V) != 0 ||
		len(tasks[2].DependsOn.V) != 1 || tasks[2].DependsOn.V[0] != tasks[0].ID {
		t.Fatalf("dependencies %v %v %v", tasks[0].DependsOn.V, tasks[1].DependsOn.V, tasks[2].DependsOn.V)
	}
	var n int64
	db.Model(&model.AgentTask{}).Where("kind = ?", agentproto.TaskAgentUpgrade).Count(&n)
	if n != 3 {
		t.Fatalf("%d tasks stored", n)
	}
	var audits int64
	db.Model(&model.AuditLog{}).Where("action = ? AND summary = ? AND result = ?", "updates.agents", "3 台服务器", "ok").Count(&audits)
	if audits != 1 {
		t.Fatalf("audit rows %d", audits)
	}

	// default: one server first, the others once it is back healthy; the
	// agent address wins over the public URL
	site.AgentURL = "https://agent.example"
	a.d.Settings.SetSite(site)
	body, _ = json.Marshal(map[string]any{"server_ids": []string{servers[1].ID, servers[0].ID, servers[2].ID}})
	code, out = a.do(t, "POST", "/updates/agents", string(body))
	raw, _ = json.Marshal(out["data"])
	var staged struct {
		Tasks   []model.AgentTask `json:"tasks"`
		Rollout Rollout           `json:"rollout"`
	}
	if err := json.Unmarshal(raw, &staged); err != nil || code != 201 || len(staged.Tasks) != 1 || staged.Tasks[0].ServerID != servers[1].ID {
		t.Fatalf("staged: %d %s", code, raw)
	}
	r := staged.Rollout
	if r.State != RolloutFirst || r.First != servers[1].ID || len(r.Rest) != 2 || r.FirstTask != staged.Tasks[0].ID {
		t.Fatalf("rollout %+v", r)
	}
	if u := staged.Tasks[0].Params.V["url"]; u != "https://agent.example/api/agent/v1/download/mahiru-agent-linux-arm64" {
		t.Fatalf("url %v", u)
	}
	// a second upgrade while this one runs is refused
	if code, _ := a.do(t, "POST", "/updates/agents", string(body)); code != 409 {
		t.Fatalf("second rollout: %d", code)
	}
	// DELETE /updates/agents/rollout cancels the active rollout and unblocks future upgrades
	if code, out := a.do(t, "DELETE", "/updates/agents/rollout", ""); code != 200 || out["data"].(map[string]any)["state"] != RolloutFailed {
		t.Fatalf("cancel rollout: %d %v", code, out)
	}
	if code, _ := a.do(t, "DELETE", "/updates/agents/rollout", ""); code != 404 {
		t.Fatalf("cancel inactive rollout: %d", code)
	}

	// unknown server, architecture without a binary
	before := countTasks(t, a)
	if code, out := a.do(t, "POST", "/updates/agents", `{"server_ids":["srv_nope"]}`); code != 400 || errCode(out) != "validation_failed" {
		t.Fatalf("unknown server: %d %v", code, out)
	}
	if code, out := a.do(t, "POST", "/updates/agents", `{"server_ids":["`+servers[3].ID+`"]}`); code != 400 || !strings.Contains(out["error"].(map[string]any)["message"].(string), "riscv64") {
		t.Fatalf("riscv64: %d %v", code, out)
	}
	// a good server listed before a bad one: nothing starts on it either
	if code, out := a.do(t, "POST", "/updates/agents", `{"server_ids":["`+servers[0].ID+`","srv_nope"]}`); code != 400 || errCode(out) != "validation_failed" {
		t.Fatalf("good then unknown server: %d %v", code, out)
	}
	if countTasks(t, a) != before {
		t.Fatal("refused upgrades create no task")
	}
	db.Model(&model.AuditLog{}).Where("action = ? AND result = ?", "updates.agents", "failed").Count(&audits)
	if audits != 3 {
		t.Fatalf("failed upgrades are audited: %d", audits)
	}
}

func countTasks(t *testing.T, a *testApp) int64 {
	t.Helper()
	var n int64
	a.d.DB.Model(&model.AgentTask{}).Count(&n)
	return n
}
