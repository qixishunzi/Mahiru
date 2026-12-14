// Package clock holds the panel's time zone (site setting 时区): calendar
// days and months — today's and this month's traffic, the 30-day chart,
// report ranges, plan and server quota resets — begin at midnight there,
// not at UTC midnight (08:00 in China).
package clock

import (
	"sync/atomic"
	"time"
	_ "time/tzdata" // zone data even where the host has none
)

// DefaultZone is used until the site setting says otherwise.
const DefaultZone = "Asia/Shanghai"

var loc atomic.Pointer[time.Location]

func init() {
	l, err := time.LoadLocation(DefaultZone)
	if err != nil {
		l = time.UTC
	}
	loc.Store(l)
}

// Valid reports whether name is a time zone ("" means the default).
func Valid(name string) bool {
	if name == "" {
		return true
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// SetZone switches the panel's time zone ("" = DefaultZone).
func SetZone(name string) error {
	if name == "" {
		name = DefaultZone
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		return err
	}
	loc.Store(l)
	return nil
}

// Loc is the panel's time zone.
func Loc() *time.Location { return loc.Load() }

// Date is local midnight of a calendar date (as a UTC instant); out-of-range
// days and months roll over as with time.Date.
func Date(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, Loc()).UTC()
}

// DayStart is the start of t's local day.
func DayStart(t time.Time) time.Time {
	l := t.In(Loc())
	return Date(l.Year(), l.Month(), l.Day())
}

// MonthStart is the start of t's local month.
func MonthStart(t time.Time) time.Time {
	l := t.In(Loc())
	return Date(l.Year(), l.Month(), 1)
}

// Local is t in the panel's time zone (year, month and day of the calendar).
func Local(t time.Time) time.Time { return t.In(Loc()) }

// DayKey is t's local date, "2006-01-02".
func DayKey(t time.Time) string { return t.In(Loc()).Format("2006-01-02") }

// HourStart is the start of t's hour in the panel's time zone (for zones
// with half-hour offsets this is not the UTC hour; preserving t's zone offset
// keeps both hours of an autumn DST fall-back distinct and monotonic).
func HourStart(t time.Time) time.Time {
	loc := Loc()
	l := t.In(loc)
	name, off := l.Zone()
	return time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), 0, 0, 0, time.FixedZone(name, off)).In(loc)
}
