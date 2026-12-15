package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/clock"
	"mahiru/internal/database"
	"mahiru/internal/deps"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func testDB(t *testing.T) *gorm.DB {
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
	return db
}

func TestQuotaCycle(t *testing.T) {
	inZone(t, "UTC")
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	from, to := quotaCycle(13, now)
	if !from.Equal(time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("day 13: %v – %v", from, to)
	}
	from, _ = quotaCycle(31, now) // out of range: the 1st, as the scheduler does
	if !from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("day 31: %v", from)
	}
}

func TestDailyTrafficFillsEmptyDays(t *testing.T) {
	inZone(t, "UTC")
	db := testDB(t)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimTotal, DimID: "all", TS: time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC), Up: 5, Down: 50})
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimTotal, DimID: "all", TS: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Up: 9, Down: 9})
	days := dailyTraffic(db, now, 30)
	if len(days) != 30 || days[29].Date != "2026-12-10" || days[0].Date != "2026-11-11" {
		t.Fatalf("range: %s … %s (%d)", days[0].Date, days[len(days)-1].Date, len(days))
	}
	if days[27] != (DayTraffic{Date: "2026-12-08", Up: 5, Down: 50}) || days[28].Up+days[28].Down != 0 {
		t.Fatalf("values: %+v %+v", days[27], days[28])
	}
}

// Users fall into quota buckets by the fullest of their limited plans;
// online users come from the online servers' heartbeats.
func TestUserStatsAndStates(t *testing.T) {
	db := testDB(t)
	now := time.Now().UTC()
	mk := func(name string) string {
		u := model.User{Username: name, Status: model.StatusActive}
		db.Create(&u)
		return u.ID
	}
	ent := func(uid string, limit, used int64, status string, expires *time.Time, unlimited bool) {
		db.Create(&model.UserEntitlement{UserID: uid, PlanID: "pln_x", TrafficLimit: limit, UsedDown: used, Status: status, ExpiresAt: expires, Unlimited: unlimited})
	}
	soon := now.Add(48 * time.Hour)
	past := now.Add(-48 * time.Hour)
	light, near, over, unl, gone := mk("light"), mk("near"), mk("over"), mk("unl"), mk("gone")
	ent(light, 100, 10, model.EntActive, nil, false)
	ent(near, 100, 85, model.EntActive, &soon, false)
	ent(over, 100, 20, model.EntExhausted, nil, false)
	ent(over, 100, 5, model.EntActive, nil, false) // a second plan
	ent(unl, 0, 999, model.EntActive, nil, true)
	ent(gone, 100, 0, model.EntExpired, &past, false)
	db.Create(&model.Server{Name: "s1", Status: model.ServerOnline, LastMetrics: model.J(map[string]any{"online_ips": map[string]any{light: 2}})})
	db.Create(&model.Server{Name: "s2", Status: model.ServerOffline, LastMetrics: model.J(map[string]any{"online_ips": map[string]any{near: 1}})})

	st := userStats(db, now)
	if st.Total != 5 || st.MultiPlan != 1 || st.Online != 1 || st.OnlineIDs[light] != 2 {
		t.Fatalf("counts: %+v", st)
	}
	if st.OverQuota != 1 || st.NearQuota != 1 || st.QuotaBuckets != [5]int64{1, 0, 0, 1, 1} {
		t.Fatalf("quota: over %d near %d buckets %v", st.OverQuota, st.NearQuota, st.QuotaBuckets)
	}
	if st.Expiring != 1 || st.Expired != 1 || len(st.DailyActive) != 30 {
		t.Fatalf("expiry: %+v", st)
	}
	for state, want := range map[string]string{"online": light, "near": near, "over": over, "expiring": near, "expired": gone} {
		if got := usersByState(db, state, now); len(got) != 1 || got[0] != want {
			t.Errorf("%s: %v", state, got)
		}
	}
}

// inZone runs a test with the panel's time zone set to name.
func inZone(t *testing.T, name string) {
	t.Helper()
	if err := clock.SetZone(name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clock.SetZone("") }) // back to the default
}

// In China the cycle and the days begin at 16:00 UTC the day before.
func TestCalendarInChina(t *testing.T) {
	inZone(t, "Asia/Shanghai")
	now := time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC) // 04:00 on 13 Dec in Beijing
	from, to := quotaCycle(13, now)
	if !from.Equal(time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2027, 1, 12, 16, 0, 0, 0, time.UTC)) {
		t.Fatalf("cycle %v – %v", from, to)
	}
	db := testDB(t)
	db.Create(&model.TrafficAggregate{Bucket: "day", Dim: model.DimTotal, DimID: "all", TS: time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC), Up: 1, Down: 2})
	days := dailyTraffic(db, now, 2)
	if days[1] != (DayTraffic{Date: "2026-12-13", Up: 1, Down: 2}) || days[0].Date != "2026-12-12" {
		t.Fatalf("days %+v", days)
	}
}

func TestDashboardSummaryLiteAndTopology(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testDB(t)
	now := time.Now().UTC()

	// Seed users, servers, nodes, chains, tasks and forward rule for summary & topology.
	u1 := model.User{Username: "active1", Status: model.StatusActive}
	u2 := model.User{Username: "disabled1", Status: model.StatusDisabled}
	u3 := model.User{Username: "banned1", Status: model.StatusBanned}
	db.Create(&u1)
	db.Create(&u2)
	db.Create(&u3)
	db.Create(&model.UserEntitlement{UserID: u1.ID, PlanID: "pln_1", Status: model.EntExpired})

	s1 := model.Server{Name: "srv-a", Status: model.ServerOnline, CommAddress: "203.0.113.10", MonthlyQuotaBytes: 1000, QuotaUsedBytes: 250, QuotaResetDay: 1,
		LastMetrics: model.J(map[string]any{
			"cpu":         25.0,
			"net_rx_rate": 1024.0,
			"net_tx_rate": 512.0,
			"online_ips":  map[string]any{u1.ID: 2},
			"online":      map[string]any{u1.ID: map[string]any{"conns": 3, "up_bps": 100, "down_bps": 200, "ips": []any{"1.1.1.1", "2.2.2.2"}}},
		})}
	s2 := model.Server{Name: "srv-b", Status: model.ServerOffline, PublicIPv4: "203.0.113.20", Maintenance: true, LastApplyError: "apply failed"}
	db.Create(&s1)
	db.Create(&s2)

	db.Create(&model.Node{Name: "n1", Type: model.NodeDirect, ServerID: &s1.ID, Enabled: true, Health: "healthy"})
	db.Create(&model.Node{Name: "n2", Type: model.NodeDirect, ServerID: &s2.ID, Enabled: true, Health: "unhealthy", Maintenance: true})

	ch := model.ForwardChain{Name: "ch1", Status: model.ChainActive}
	chFail := model.ForwardChain{Name: "ch2", Status: model.ChainError}
	db.Create(&ch)
	db.Create(&chFail)
	db.Create(&model.ForwardRule{ServerID: s1.ID, ChainID: &ch.ID, Name: "r1", Enabled: true,
		Targets: model.J([]model.ForwardTarget{{Address: "203.0.113.20", Port: 443}})})
	db.Create(&model.AgentTask{ServerID: s1.ID, Kind: "speedtest.run", Status: model.TaskSucceeded})
	db.Create(&model.TrafficAggregate{Bucket: "hour", Dim: model.DimUser, DimID: u1.ID, TS: now.Add(-time.Hour).Truncate(time.Hour), Up: 10, Down: 20})

	m := &module{d: &deps.Deps{DB: db}}
	call := func(path string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, path, nil)
		var err error
		if path == "/dashboard/topology" {
			err = m.topology(c)
		} else {
			err = m.summary(c)
		}
		if err != nil {
			t.Fatalf("%s error: %v", path, err)
		}
		var env struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		return env.Data
	}

	// Full summary includes top, top_totals, and recent_tasks.
	full := call("/dashboard/summary")
	for _, k := range []string{"users", "servers", "nodes", "chains", "resources", "traffic", "top", "top_totals", "daily", "server_quota", "online", "recent_tasks", "recent_events"} {
		if _, ok := full[k]; !ok {
			t.Fatalf("full summary missing key %q", k)
		}
	}
	users := full["users"].(map[string]any)
	if users["total"].(float64) != 3 || users["active"].(float64) != 1 || users["disabled"].(float64) != 1 || users["banned"].(float64) != 1 || users["expired"].(float64) != 1 {
		t.Fatalf("users counts mismatch: %+v", users)
	}
	srvs := full["servers"].(map[string]any)
	if srvs["total"].(float64) != 2 || srvs["online"].(float64) != 1 || srvs["offline"].(float64) != 1 || srvs["error"].(float64) != 1 || srvs["maintenance"].(float64) != 1 {
		t.Fatalf("servers counts mismatch: %+v", srvs)
	}
	nds := full["nodes"].(map[string]any)
	if nds["total"].(float64) != 2 || nds["available"].(float64) != 1 || nds["unhealthy"].(float64) != 1 || nds["maintenance"].(float64) != 1 {
		t.Fatalf("nodes counts mismatch: %+v", nds)
	}
	chs := full["chains"].(map[string]any)
	if chs["total"].(float64) != 2 || chs["active"].(float64) != 1 || chs["failed"].(float64) != 1 {
		t.Fatalf("chains counts mismatch: %+v", chs)
	}
	online := full["online"].(map[string]any)
	if online["users"].(float64) != 1 || online["devices"].(float64) != 2 {
		t.Fatalf("online mismatch: %+v", online)
	}

	// Lite summary omits top, top_totals, and recent_tasks while keeping core sections identical.
	lite := call("/dashboard/summary?lite=1")
	for _, omitted := range []string{"top", "top_totals", "recent_tasks"} {
		if _, ok := lite[omitted]; ok {
			t.Fatalf("lite summary should omit %q", omitted)
		}
	}
	for _, kept := range []string{"users", "servers", "nodes", "chains", "resources", "traffic", "daily", "server_quota", "online", "recent_events"} {
		if _, ok := lite[kept]; !ok {
			t.Fatalf("lite summary missing key %q", kept)
		}
	}

	// Topology resolves server public IP into a server-to-server chain edge without N+1 queries.
	topo := call("/dashboard/topology")
	edges := topo["edges"].([]any)
	foundChain := false
	for _, raw := range edges {
		e := raw.(map[string]any)
		if e["kind"] == "chain" && e["from"] == s1.ID && e["to"] == s2.ID {
			foundChain = true
		}
	}
	if !foundChain {
		t.Fatalf("topology did not resolve target server address to edge %s -> %s: %+v", s1.ID, s2.ID, edges)
	}
}
