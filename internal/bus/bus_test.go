package bus

import "testing"

// A subscriber that falls behind is disconnected, never left silently
// missing events.
func TestSlowSubscriberIsDisconnected(t *testing.T) {
	b := New()
	ch, cancel := b.Subscribe()
	defer cancel()
	for i := 0; i < 300; i++ {
		b.Publish(Event{Type: "card.updated", Data: i})
	}
	n := 0
	for range ch {
		n++
	}
	if n != 256 {
		t.Fatalf("got %d buffered events before the close, want 256", n)
	}
	cancel() // must not panic on the already-closed channel
	other, cancelOther := b.Subscribe()
	defer cancelOther()
	b.Publish(Event{Type: "card.updated"})
	if msg := <-other; len(msg) == 0 {
		t.Fatal("a fresh subscriber gets events")
	}
}
