// Package events is antro's in-process event bus. Features talk to each other by
// publishing domain events ("post.submitted", "post.approved", ...) instead of
// calling each other, so a new feature can subscribe without changing publishers.
package events

import (
	"strings"
	"sync"
	"time"
)

// Event is one thing that happened.
type Event struct {
	Type  string    // dotted name, e.g. "post.approved"
	At    time.Time // when it happened (UTC)
	Actor string    // "person", "agent:<name>", "rule" or "system"
	Data  any       // event-specific payload
}

// Handler receives events. Handlers run synchronously in Publish's goroutine,
// so they must be quick; long work should be handed to a worker.
type Handler func(Event)

// Bus publishes events to subscribers.
type Bus interface {
	Publish(Event)
	// Subscribe registers h for every event whose Type starts with prefix
	// ("" matches everything). It returns a function that unsubscribes.
	Subscribe(prefix string, h Handler) (unsubscribe func())
}

type sub struct {
	id     int
	prefix string
	h      Handler
}

// Memory is the default in-process Bus.
type Memory struct {
	mu   sync.RWMutex
	next int
	subs []sub
}

// NewMemory returns an empty in-process bus.
func NewMemory() *Memory { return &Memory{} }

// Publish delivers e to every matching subscriber.
func (b *Memory) Publish(e Event) {
	b.mu.RLock()
	matched := make([]Handler, 0, len(b.subs))
	for _, s := range b.subs {
		if strings.HasPrefix(e.Type, s.prefix) {
			matched = append(matched, s.h)
		}
	}
	b.mu.RUnlock()
	for _, h := range matched {
		h(e)
	}
}

// Subscribe implements Bus.
func (b *Memory) Subscribe(prefix string, h Handler) func() {
	b.mu.Lock()
	b.next++
	id := b.next
	b.subs = append(b.subs, sub{id: id, prefix: prefix, h: h})
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		for i, s := range b.subs {
			if s.id == id {
				b.subs = append(b.subs[:i], b.subs[i+1:]...)
				return
			}
		}
	}
}
