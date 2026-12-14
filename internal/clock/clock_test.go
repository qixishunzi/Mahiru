package clock

import (
	"testing"
	"time"
)

func TestHourStartMonotonicAcrossAutumnDSTAndHalfHourZones(t *testing.T) {
	prev := Loc().String()
	t.Cleanup(func() { _ = SetZone(prev) })

	if err := SetZone("America/New_York"); err != nil {
		t.Fatal(err)
	}
	// 2026-11-01: 01:00-04:00 (05:00Z) -> 01:00-05:00 (06:00Z) -> 02:00-05:00 (07:00Z)
	first1AM, _ := time.Parse(time.RFC3339, "2026-11-01T01:30:00-04:00")
	second1AM, _ := time.Parse(time.RFC3339, "2026-11-01T01:30:00-05:00")

	h1 := HourStart(first1AM).UTC()
	h2 := HourStart(second1AM).UTC()
	if !h1.Equal(time.Date(2026, 11, 1, 5, 0, 0, 0, time.UTC)) {
		t.Fatalf("first 1AM EDT HourStart = %s, want 2026-11-01T05:00:00Z", h1.Format(time.RFC3339))
	}
	if !h2.Equal(time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)) {
		t.Fatalf("second 1AM EST HourStart = %s, want 2026-11-01T06:00:00Z", h2.Format(time.RFC3339))
	}
	if !h2.After(h1) {
		t.Fatalf("HourStart not monotonic across DST fall-back: h1=%s h2=%s", h1, h2)
	}

	// Half-hour zone (Asia/Kolkata, UTC+05:30): local hour starts at :30 UTC.
	if err := SetZone("Asia/Kolkata"); err != nil {
		t.Fatal(err)
	}
	istSample := time.Date(2026, 11, 1, 1, 15, 0, 0, time.UTC) // 06:45 IST -> 06:00 IST = 00:30 UTC
	hIST := HourStart(istSample).UTC()
	if !hIST.Equal(time.Date(2026, 11, 1, 0, 30, 0, 0, time.UTC)) {
		t.Fatalf("Asia/Kolkata HourStart = %s, want 2026-11-01T00:30:00Z", hIST.Format(time.RFC3339))
	}
}
