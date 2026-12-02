// Package events is an in-process publish/subscribe bus. It decouples
// resource changes from their consequences (desired-state rebuilds, cache
// invalidation, SSE pushes to browsers).
package events

import (
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Event is a published message.
type Event struct {
	Topic string    `json:"topic"`
	At    time.Time `json:"at"`
	Data  any       `json:"data"`
}

// ResourceChange is published by the CRUD engine and domain services on
// topic "resource.<name>".
type ResourceChange struct {
	Resource string `json:"resource"`
	Op       string `json:"op"` // create update delete
	ID       string `json:"id"`
	Before   any    `json:"-"`
	After    any    `json:"-"`
}

type subscriber struct {
	id      int
	prefix  string
	ch      chan Event
	handler func(Event)
}

// Bus delivers events to synchronous handlers and buffered channels.
type Bus struct {
	mu     sync.RWMutex
	subs   map[int]*subscriber
	nextID int
}

// New creates a bus.
func New() *Bus { return &Bus{subs: map[int]*subscriber{}} }

// Publish delivers an event. Handlers run synchronously in the caller's
// goroutine (they must be fast); channel subscribers drop events when full.
func (b *Bus) Publish(topic string, data any) {
	ev := Event{Topic: topic, At: time.Now().UTC(), Data: data}
	b.mu.RLock()
	subs := make([]*subscriber, 0, len(b.subs))
	for _, s := range b.subs {
		if s.prefix == "" || strings.HasPrefix(topic, s.prefix) {
			subs = append(subs, s)
		}
	}
	b.mu.RUnlock()
	for _, s := range subs {
		if s.handler != nil {
			func() {
				defer func() {
					if r := recover(); r != nil {
						slog.Error("event handler panic", "topic", topic, "panic", r)
					}
				}()
				s.handler(ev)
			}()
			continue
		}
		select {
		case s.ch <- ev:
		default:
		}
	}
}

// Handle registers a synchronous handler for topics with prefix.
func (b *Bus) Handle(prefix string, fn func(Event)) (cancel func()) {
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	b.subs[id] = &subscriber{id: id, prefix: prefix, handler: fn}
	b.mu.Unlock()
	return func() { b.mu.Lock(); delete(b.subs, id); b.mu.Unlock() }
}

// Subscribe returns a buffered channel receiving topics with prefix.
func (b *Bus) Subscribe(prefix string, buf int) (<-chan Event, func()) {
	ch := make(chan Event, buf)
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	b.subs[id] = &subscriber{id: id, prefix: prefix, ch: ch}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, id)
		b.mu.Unlock()
	}
}
