package monitor

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/deps"
	"mahiru/internal/httpx"
	"mahiru/internal/model"
)

func TestLedgerHourlyGroupingAndDrilldown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := testDB(t)
	m := &module{d: &deps.Deps{DB: db}}

	h22 := time.Date(2026, 12, 15, 14, 0, 0, 0, time.UTC) // 22:00 UTC+8
	h21 := h22.Add(-time.Hour)
	adjAt := h22.Add(15 * time.Minute)

	rows := []model.TrafficLedger{
		{At: h22, UserID: "usr_1", EntitlementID: "ent_1", NodeID: "nod_hk", ServerID: "srv_1", Kind: model.LedgerUsage, RawUp: 100, RawDown: 200, BilledUp: 100, BilledDown: 200, Note: "倍率 上行 1 下行 1"},
		{At: h22, UserID: "usr_1", EntitlementID: "ent_1", NodeID: "nod_ix", ServerID: "srv_2", Kind: model.LedgerUsage, RawUp: 500, RawDown: 5000, BilledUp: 1000, BilledDown: 10000, Note: "倍率 上行 2 下行 2"},
		{At: h22, UserID: "usr_1", EntitlementID: "ent_1", NodeID: "nod_us", ServerID: "srv_3", Kind: model.LedgerUsage, RawUp: 50, RawDown: 150, BilledUp: 50, BilledDown: 150, Note: "倍率 上行 1 下行 1"},
		{At: adjAt, UserID: "usr_1", EntitlementID: "ent_1", Kind: model.LedgerAdjust, Note: "手动调整 +10 GB", ActorID: "adm_1"},
		{At: h21, UserID: "usr_1", EntitlementID: "ent_1", NodeID: "nod_ix", ServerID: "srv_2", Kind: model.LedgerUsage, RawUp: 10, RawDown: 90, BilledUp: 20, BilledDown: 180, Note: "倍率 上行 2 下行 2"},
		{At: h22, UserID: "usr_2", EntitlementID: "ent_2", NodeID: "nod_hk", ServerID: "srv_1", Kind: model.LedgerUsage, RawUp: 7, RawDown: 9, BilledUp: 7, BilledDown: 9, Note: "倍率 上行 1 下行 1"},
	}
	for i := range rows {
		if err := db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	call := func(q url.Values) struct {
		Data []ledgerRow `json:"data"`
		Meta httpx.Meta  `json:"meta"`
	} {
		t.Helper()
		r := gin.New()
		r.GET("/ledger", httpx.Handler(m.ledger))
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/ledger?"+q.Encode(), nil)
		r.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
		}
		var out struct {
			Data []ledgerRow `json:"data"`
			Meta httpx.Meta  `json:"meta"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v\n%s", err, w.Body.String())
		}
		return out
	}

	// 1. Grouped by hour for usr_1: 3 rows total (adjust at 14:15, usage at 14:00 summing 3 nodes, usage at 13:00).
	got := call(url.Values{"user_id": {"usr_1"}, "group": {"hour"}})
	if got.Meta.Total != 3 || len(got.Data) != 3 {
		t.Fatalf("grouped total=%d len=%d, want 3: %+v", got.Meta.Total, len(got.Data), got.Data)
	}
	if got.Data[0].Kind != model.LedgerAdjust || got.Data[0].Note != "手动调整 +10 GB" || got.Data[0].ActorID != "adm_1" {
		t.Fatalf("first row should be adjust event: %+v", got.Data[0])
	}
	h22Row := got.Data[1]
	if h22Row.Kind != model.LedgerUsage || !h22Row.At.Equal(h22) {
		t.Fatalf("second row should be h22 usage: %+v", h22Row)
	}
	if h22Row.RawUp != 650 || h22Row.RawDown != 5350 || h22Row.BilledUp != 1150 || h22Row.BilledDown != 10350 {
		t.Fatalf("h22 sums wrong: %+v", h22Row)
	}
	if h22Row.NodeCount != 3 || h22Row.EntryCount != 3 || h22Row.NodeID != "" {
		t.Fatalf("h22 counts/node_id wrong: %+v", h22Row)
	}
	if got.Data[2].Kind != model.LedgerUsage || !got.Data[2].At.Equal(h21) || got.Data[2].NodeCount != 1 {
		t.Fatalf("third row should be h21 usage: %+v", got.Data[2])
	}

	// 2. Drill-down for usr_1 at h22 sorted by traffic descending: nod_ix (5500) -> nod_hk (300) -> nod_us (200).
	detail := call(url.Values{
		"user_id": {"usr_1"},
		"kind":    {model.LedgerUsage},
		"from":    {h22.Format(time.RFC3339)},
		"to":      {h22.Add(time.Hour).Format(time.RFC3339)},
		"sort":    {"traffic"},
	})
	if detail.Meta.Total != 3 || len(detail.Data) != 3 {
		t.Fatalf("detail total=%d len=%d, want 3", detail.Meta.Total, len(detail.Data))
	}
	wantNodes := []string{"nod_ix", "nod_hk", "nod_us"}
	for i, want := range wantNodes {
		if detail.Data[i].NodeID != want {
			t.Fatalf("detail[%d].NodeID = %q, want %q (all=%+v)", i, detail.Data[i].NodeID, want, detail.Data)
		}
	}

	// 3. Raw mode without group=hour stays backward-compatible (all 5 rows for usr_1).
	raw := call(url.Values{"user_id": {"usr_1"}})
	if raw.Meta.Total != 5 || len(raw.Data) != 5 {
		t.Fatalf("raw total=%d len=%d, want 5", raw.Meta.Total, len(raw.Data))
	}
}
