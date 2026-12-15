package node

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/crud"
	"mahiru/internal/database"
	"mahiru/internal/model"
	"mahiru/pkg/secret"
)

func presentDB(t *testing.T) *gorm.DB {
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

func listCtx(db *gorm.DB, query string) *crud.Ctx {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/nodes?"+query, nil)
	return &crud.Ctx{Gin: c, DB: db}
}

// The node list shows the protocol, the address clients dial and the plans
// offering each node; ?protocol= filters by the terminating inbound.
func TestNodeListPresentation(t *testing.T) {
	db := presentDB(t)
	srv := model.Server{Name: "us", CommAddress: "203.0.113.9"}
	db.Create(&srv)
	vless := model.Inbound{ServerID: srv.ID, Name: "v", Tag: "in-v", Protocol: "vless", Port: 40828,
		Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "reality"})}
	ss := model.Inbound{ServerID: srv.ID, Name: "s", Tag: "in-s", Protocol: "shadowsocks", Port: 40991,
		Settings: model.J(map[string]any{"method": "2022-blake3-aes-128-gcm"})}
	classic := model.Inbound{ServerID: srv.ID, Name: "c", Tag: "in-c", Protocol: "shadowsocks", Port: 40992,
		Settings: model.J(map[string]any{"method": "aes-256-gcm"})}
	db.Create(&classic)
	db.Create(&model.Node{Name: "US SS classic", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &classic.ID})
	db.Create(&vless)
	db.Create(&ss)
	direct := model.Node{Name: "US VLESS", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &vless.ID}
	custom := model.Node{Name: "US SS", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &ss.ID, Host: "ddns.example.com"}
	db.Create(&direct)
	db.Create(&custom)
	relay := model.Node{Name: "CN→US", Type: model.NodeRelay, TargetNodeID: &direct.ID, Host: "198.51.100.1", Port: 39271}
	db.Create(&relay)
	db.Create(&model.Plan{Name: "Basic", NodeIDs: model.J([]string{direct.ID, relay.ID})})

	c := listCtx(db, "")
	got := present(c, &direct).(listed)
	if got.Protocol != "vless" || got.Security != "reality" || got.Connect != "203.0.113.9:40828" || len(got.Plans) != 1 || got.Plans[0].Name != "Basic" {
		t.Fatalf("direct: %+v", got)
	}
	if got := present(c, &custom).(listed); got.Protocol != "shadowsocks2022" || got.Connect != "ddns.example.com:40991" || len(got.Plans) != 0 {
		t.Fatalf("custom address: %+v", got)
	}
	if got := present(c, &relay).(listed); got.Protocol != "vless" || got.Connect != "198.51.100.1:39271" || len(got.Plans) != 1 {
		t.Fatalf("relay: %+v", got)
	}

	var ids []string
	scope(listCtx(db, "protocol=vless"), db.Model(&model.Node{})).Order("name").Pluck("name", &ids)
	if len(ids) != 2 || ids[0] != "CN→US" || ids[1] != "US VLESS" {
		t.Fatalf("protocol filter: %v", ids)
	}
	var classicNames []string
	scope(listCtx(db, "protocol=shadowsocks"), db.Model(&model.Node{})).Pluck("name", &classicNames)
	if len(classicNames) != 1 || classicNames[0] != "US SS classic" {
		t.Fatalf("classic shadowsocks filter: %v", classicNames)
	}
	counts, err := protocolCounts(db)
	if err != nil || len(counts) != 3 || counts[0] != (ProtocolCount{"vless", 2}) || counts[1] != (ProtocolCount{"shadowsocks", 1}) ||
		counts[2] != (ProtocolCount{"shadowsocks2022", 1}) {
		t.Fatalf("counts: %+v %v", counts, err)
	}

	// Verify presentMany matches present across direct, custom-host, relay, outbound, landing-link and routing-policy nodes.
	pol := model.RoutingPolicy{Name: "Split-AI"}
	db.Create(&pol)
	outDirect := model.Outbound{Name: "WARP-Exit", Tag: "o-warp", Kind: model.OutboundDirect}
	db.Create(&outDirect)
	outLanding := model.Outbound{Name: "Link-Out", Tag: "o-land", Kind: model.OutboundLanding, NodeID: &direct.ID}
	db.Create(&outLanding)
	nOut := model.Node{Name: "With Outbound", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &vless.ID, OutboundID: &outDirect.ID}
	nLand := model.Node{Name: "With Landing", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &vless.ID, OutboundID: &outLanding.ID}
	nPol := model.Node{Name: "With Policy", Type: model.NodeDirect, ServerID: &srv.ID, InboundID: &vless.ID, RoutingPolicyID: &pol.ID}
	db.Create(&nOut)
	db.Create(&nLand)
	db.Create(&nPol)
	db.Create(&model.Plan{Name: "Pro", Sort: 1, NodeIDs: model.J([]string{direct.ID, nPol.ID})})

	var all []model.Node
	db.Order("name asc").Find(&all)
	batch := presentMany(c, all)
	if len(batch) != len(all) {
		t.Fatalf("presentMany len=%d, want %d", len(batch), len(all))
	}
	for i := range all {
		want := present(c, &all[i]).(listed)
		got := batch[i].(listed)
		if got.Protocol != want.Protocol || got.Transport != want.Transport || got.Security != want.Security ||
			got.Connect != want.Connect || got.ExitName != want.ExitName || len(got.Plans) != len(want.Plans) {
			t.Fatalf("node %s mismatch:\n got=%+v\nwant=%+v", all[i].Name, got, want)
		}
		for j := range want.Plans {
			if got.Plans[j] != want.Plans[j] {
				t.Fatalf("node %s plan[%d] mismatch: got=%+v want=%+v", all[i].Name, j, got.Plans[j], want.Plans[j])
			}
		}
	}
}
