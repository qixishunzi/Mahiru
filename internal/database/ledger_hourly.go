package database

import (
	"time"

	"gorm.io/gorm"

	"mahiru/internal/clock"
	"mahiru/internal/model"
)

// ledgerHourly merges the ledger's usage rows, written one per traffic batch
// (every ~30 s per user, node and server), into one row per hour, the way
// ingest now books them (traffic.biller.book): same user, entitlement,
// node, server and note, At = the hour's start. Totals do not change.
// Per-batch rows carry their batch id; hourly rows have none.
func ledgerHourly(tx *gorm.DB) error {
	type key struct {
		at                            time.Time
		user, ent, node, server, note string
	}
	next := func(from time.Time) (time.Time, bool, error) {
		var r model.TrafficLedger
		q := tx.Select("id", "at").Where("kind = ? AND batch_id <> '' AND at >= ?", model.LedgerUsage, from).Order("at").Limit(1).Find(&r)
		return r.At, r.ID != 0, q.Error
	}
	from := time.Time{}
	for {
		at, ok, err := next(from)
		if err != nil || !ok {
			return err
		}
		hour := clock.HourStart(at).UTC()
		end := hour.Add(time.Hour)
		if !end.After(at) {
			hour = at.UTC().Truncate(time.Hour)
			end = hour.Add(time.Hour)
		}
		var rows []model.TrafficLedger
		if err := tx.Where("kind = ? AND batch_id <> '' AND at >= ? AND at < ?", model.LedgerUsage, hour, end).Find(&rows).Error; err != nil {
			return err
		}
		sums := map[key]*model.TrafficLedger{}
		var order []key
		ids := make([]uint64, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.ID)
			k := key{hour, r.UserID, r.EntitlementID, r.NodeID, r.ServerID, r.Note}
			s := sums[k]
			if s == nil {
				s = &model.TrafficLedger{At: hour, UserID: r.UserID, EntitlementID: r.EntitlementID, NodeID: r.NodeID,
					ServerID: r.ServerID, Kind: model.LedgerUsage, Note: r.Note, ActorID: r.ActorID}
				sums[k] = s
				order = append(order, k)
			}
			s.RawUp += r.RawUp
			s.RawDown += r.RawDown
			s.BilledUp += r.BilledUp
			s.BilledDown += r.BilledDown
		}
		for len(ids) > 0 {
			n := min(len(ids), 500)
			if err := tx.Where("id IN ?", ids[:n]).Delete(&model.TrafficLedger{}).Error; err != nil {
				return err
			}
			ids = ids[n:]
		}
		merged := make([]model.TrafficLedger, 0, len(order))
		for _, k := range order {
			merged = append(merged, *sums[k])
		}
		if err := tx.CreateInBatches(merged, 200).Error; err != nil {
			return err
		}
		from = end
	}
}
