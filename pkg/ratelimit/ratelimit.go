// Package ratelimit provides a bounded, keyed token-bucket limiter with
// automatic eviction of idle keys.
package ratelimit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type entry struct {
	lim  *rate.Limiter
	seen time.Time
}

// Keyed limits events per key.
type Keyed struct {
	mu      sync.Mutex
	r       rate.Limit
	burst   int
	m       map[string]*entry
	maxKeys int
	lastGC  time.Time
}

// NewKeyed creates a limiter allowing `perMinute` events per minute with burst.
func NewKeyed(perMinute float64, burst int) *Keyed {
	return &Keyed{r: rate.Limit(perMinute / 60), burst: burst, m: map[string]*entry{}, maxKeys: 100000}
}

// Allow reports whether an event for key may happen now.
func (k *Keyed) Allow(key string) bool {
	return k.AllowN(key, 1)
}

// AllowN reports whether n events for key may happen now.
func (k *Keyed) AllowN(key string, n int) bool {
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	if now.Sub(k.lastGC) > time.Minute || len(k.m) > k.maxKeys {
		k.gc(now)
	}
	e, ok := k.m[key]
	if !ok {
		if len(k.m) >= k.maxKeys {
			// Under extreme key cardinality fail closed for new keys.
			return false
		}
		e = &entry{lim: rate.NewLimiter(k.r, k.burst)}
		k.m[key] = e
	}
	e.seen = now
	return e.lim.AllowN(now, n)
}

// Custom checks a key against an explicit per-minute limit (used by API tokens
// that carry their own limits).
func (k *Keyed) Custom(key string, perMinute int) bool {
	if perMinute <= 0 {
		return true
	}
	now := time.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	e, ok := k.m[key]
	want := rate.Limit(float64(perMinute) / 60)
	if !ok || e.lim.Limit() != want {
		e = &entry{lim: rate.NewLimiter(want, perMinute)}
		k.m[key] = e
	}
	e.seen = now
	return e.lim.AllowN(now, 1)
}

func (k *Keyed) gc(now time.Time) {
	k.lastGC = now
	for key, e := range k.m {
		if now.Sub(e.seen) > 10*time.Minute {
			delete(k.m, key)
		}
	}
}
