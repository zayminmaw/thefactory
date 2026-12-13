// Package bus fans server events out to SSE subscribers.
package bus

import (
	"encoding/json"
	"sync"
)

// Event is one message on the live stream.
type Event struct {
	Type      string `json:"type"` // card.updated | card.deleted | run.event | run.updated | backend.status | gate.updated | project.updated | idea.updated
	ProjectID int64  `json:"project_id,omitempty"`
	Data      any    `json:"data"`
}

type Bus struct {
	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

func New() *Bus { return &Bus{subs: map[chan []byte]struct{}{}} }

// Subscribe returns a channel of JSON-encoded events and a cancel func.
// Slow subscribers drop events rather than block publishers.
func (b *Bus) Subscribe() (<-chan []byte, func()) {
	ch := make(chan []byte, 256)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
		b.mu.Unlock()
	}
}

func (b *Bus) Publish(e Event) {
	b.mu.Lock()
	n := len(b.subs)
	b.mu.Unlock()
	if n == 0 {
		return // nobody listening: skip encoding
	}
	msg, err := json.Marshal(e)
	if err != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- msg:
		default:
		}
	}
}
