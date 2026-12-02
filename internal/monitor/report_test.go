package monitor

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/deps"
	"mahiru/internal/model"
)

func call(t *testing.T, h func(*gin.Context) error, query string, out any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/x?"+query, nil)
	if err := h(c); err != nil {
		t.Fatal(err)
	}
	var env struct{ Data json.RawMessage }
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("%v: %s", err, w.Body.String())
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		t.Fatal(err)
	}
}

// Traffic is split per server into its parts by the browser's days; one
// user's traffic per server, node and day; one node's per user.
func TestTrafficReports(t *testing.T) {
	db := testDB(t)
	m := &module{d: &deps.Deps{DB: db}}
	hk := model.Server{Name: "HK"}
	us := model.Server{Name: "US"}
	db.Create(&hk)
	db.Create(&us)
	u := model.User{Username: "yuan"}
	db.Create(&u)
	n1 := model.Node{Name: "HK SS", ServerID: &hk.ID}
	n2 := model.Node{Name: "US VLESS", ServerID: &us.ID}
	db.Create(&n1)
	db.Create(&n2)
	fr := model.ForwardRule{ServerID: hk.ID, Name: "fwd"}
	db.Create(&fr)
	probe := model.LinkCredential{OwnerKind: "probe", OwnerID: n2.ID, Identity: "l.p"}
	db.Create(&probe)

	now := time.Now().UTC()
	// 23:30 UTC yesterday is today in UTC+8: the browser's day decides
	late := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Add(-30 * time.Minute)
	hour := late.Truncate(time.Hour)
	agg := func(dim, id string, up, down int64) {
		db.Create(&model.TrafficAggregate{Bucket: "hour", Dim: dim, DimID: id, TS: hour, Up: up, Down: down})
	}
	agg(model.DimIface, hk.ID+"/eth0", 1000, 1000)
	agg(model.DimIface, hk.ID+"/mhs1", 999, 999) // tunnels are not the network interface
	agg(model.DimServer, hk.ID, 300, 500)
	agg(model.DimForwardRule, fr.ID, 50, 50)
	agg(model.DimLink, probe.ID, 7, 3)
	db.Create(&model.TrafficLedger{At: late, UserID: u.ID, NodeID: n1.ID, ServerID: hk.ID, Kind: model.LedgerUsage, RawUp: 300, RawDown: 500, BilledUp: 300, BilledDown: 500})
	db.Create(&model.TrafficLedger{At: late, UserID: u.ID, NodeID: n2.ID, ServerID: us.ID, Kind: model.LedgerUsage, RawUp: 10, RawDown: 90, BilledUp: 20, BilledDown: 180})
	db.Create(&model.TrafficIPRecord{Hour: hour, UserID: u.ID, NodeID: n1.ID, IP: "203.0.113.5", Up: 1, Down: 2})

	cst := late.In(time.FixedZone("", 8*3600)).Format("2006-01-02")
	q := "tz=480&from=" + cst + "&to=" + cst

	var srv struct {
		Total   trafficParts
		Days    []dayParts
		Servers []serverReport
	}
	call(t, m.reportServers, q, &srv)
	if len(srv.Days) != 1 || srv.Days[0].Day != cst {
		t.Fatalf("days %+v", srv.Days)
	}
	if srv.Total != (trafficParts{Iface: 2010, Node: 800, Forward: 100, Probe: 10, Other: 1100}) {
		t.Fatalf("total %+v", srv.Total)
	}
	if srv.Servers[0].Name != "HK" || srv.Servers[0].Parts.Iface != 2000 || len(srv.Servers[0].Users) != 1 || srv.Servers[0].Users[0].Name != "yuan" {
		t.Fatalf("HK %+v", srv.Servers[0])
	}
	if srv.Servers[1].Parts != (trafficParts{Iface: 10, Probe: 10}) {
		t.Fatalf("US without interface counters %+v", srv.Servers[1].Parts)
	}

	var ur struct {
		Up, Down, Billed int64
		Servers          []userServer
		Nodes            []rankItem
		Days             []userDay
		IPs              []userIP
	}
	call(t, m.reportUser, q+"&user_id="+u.ID, &ur)
	if ur.Up != 310 || ur.Down != 590 || ur.Billed != 1000 || len(ur.Servers) != 2 || ur.Servers[0].Name != "HK" ||
		len(ur.Servers[0].Nodes) != 1 || ur.Nodes[1].Name != "US VLESS" || ur.Days[0].Billed != 1000 || len(ur.IPs) != 1 {
		t.Fatalf("user %+v", ur)
	}

	var nr struct {
		Up, Down int64
		Users    []rankItem
	}
	call(t, m.reportNode, q+"&node_id="+n1.ID, &nr)
	if nr.Up != 300 || nr.Down != 500 || len(nr.Users) != 1 || nr.Users[0].Name != "yuan" {
		t.Fatalf("node %+v", nr)
	}
}

// A user connected to two servers is one online user: connections and speed
// add up, IPs are listed once; offline servers do not count.
func TestOnlineDetail(t *testing.T) {
	db := testDB(t)
	mk := func(name, status string, online map[string]any) {
		db.Create(&model.Server{Name: name, Status: status, LastMetrics: model.J(map[string]any{"online": online})})
	}
	hkNode := model.Node{Name: "广港IX - SS2022"}
	db.Create(&hkNode)
	mk("HK", model.ServerOnline, map[string]any{"usr_a": map[string]any{"conns": 3, "ips": []any{"198.51.100.2", "198.51.100.1"}, "up_bps": 100, "down_bps": 2000,
		"nodes": map[string]any{hkNode.ID: 3}}})
	mk("US", model.ServerOnline, map[string]any{"usr_a": map[string]any{"conns": 1, "ips": []any{"198.51.100.1"}, "up_bps": 5, "down_bps": 50,
		"nodes": map[string]any{"nod_gone": 1}}})
	mk("JP", "offline", map[string]any{"usr_b": map[string]any{"conns": 9, "ips": []any{"203.0.113.9"}}})
	onlineMemo.out = nil
	got := OnlineDetail(db)
	a := got["usr_a"]
	if len(got) != 1 || a == nil || a.Conns != 4 || a.UpBps != 105 || a.DownBps != 2050 ||
		len(a.IPs) != 2 || a.IPs[0] != "198.51.100.1" || len(a.Servers) != 2 {
		t.Fatalf("got %+v", got)
	}
	if len(a.Nodes) != 2 || a.Nodes[0] != (OnlineNode{ID: hkNode.ID, Name: "广港IX - SS2022", Conns: 3}) || a.Nodes[1].Name != "nod_gone" {
		t.Fatalf("nodes %+v", a.Nodes)
	}
}
