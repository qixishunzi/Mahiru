package database

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"mahiru/internal/clock"
	"mahiru/internal/model"
)

// siteZone is the time zone in the site settings (the default when unset).
func siteZone(tx *gorm.DB) *time.Location {
	name := clock.DefaultZone
	var row model.SystemSetting
	if tx.Where(&model.SystemSetting{Key: "site"}).Take(&row).Error == nil {
		if raw, err := json.Marshal(row.Value.V); err == nil {
			var site struct {
				Timezone string `json:"timezone"`
			}
			if json.Unmarshal(raw, &site) == nil && site.Timezone != "" {
				name = site.Timezone
			}
		}
	}
	if l, err := time.LoadLocation(name); err == nil {
		return l
	}
	return time.UTC
}

// localDays rebuilds the daily traffic counters on the panel's calendar days
// (they were UTC days, so "today" began at 08:00 in China) from the hourly
// counters, which reach back about a month. Older days stay as they were.
// The rebuild starts at the first UTC midnight that hourly counters cover,
// where the old daily counters end, so no hour is counted twice or lost.
func localDays(tx *gorm.DB) error {
	loc := siteZone(tx)
	var first model.TrafficAggregate
	if err := tx.Where("bucket = ?", "hour").Order("ts").Limit(1).Find(&first).Error; err != nil {
		return err
	}
	if first.TS.IsZero() {
		return nil // no hourly counters
	}
	f := first.TS.UTC()
	from := time.Date(f.Year(), f.Month(), f.Day(), 0, 0, 0, 0, time.UTC)
	if from.Before(f) {
		from = from.AddDate(0, 0, 1)
	}
	type key struct {
		dim, id string
		day     time.Time
	}
	sums := map[key]*model.TrafficAggregate{}
	rows, err := tx.Model(&model.TrafficAggregate{}).Where("bucket = ? AND ts >= ?", "hour", from).Rows()
	if err != nil {
		return err
	}
	for rows.Next() {
		var a model.TrafficAggregate
		if err := tx.ScanRows(rows, &a); err != nil {
			rows.Close()
			return err
		}
		l := a.TS.In(loc)
		k := key{a.Dim, a.DimID, time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc).UTC()}
		s := sums[k]
		if s == nil {
			s = &model.TrafficAggregate{Bucket: "day", Dim: a.Dim, DimID: a.DimID, TS: k.day}
			sums[k] = s
		}
		s.Up += a.Up
		s.Down += a.Down
		s.Billed += a.Billed
	}
	rows.Close()
	if err := tx.Where("bucket = ? AND ts >= ?", "day", from).Delete(&model.TrafficAggregate{}).Error; err != nil {
		return err
	}
	batch := make([]model.TrafficAggregate, 0, 500)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		// the first, partial local day may meet an old daily row of the same start
		err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "bucket"}, {Name: "dim"}, {Name: "dim_id"}, {Name: "ts"}},
			DoUpdates: clause.Assignments(map[string]any{
				"up":     gorm.Expr("traffic_aggregates.up + excluded.up"),
				"down":   gorm.Expr("traffic_aggregates.down + excluded.down"),
				"billed": gorm.Expr("traffic_aggregates.billed + excluded.billed"),
			}),
		}).Create(&batch).Error
		batch = batch[:0]
		return err
	}
	for _, s := range sums {
		batch = append(batch, *s)
		if len(batch) == cap(batch) {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}
