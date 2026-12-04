package events

import "testing"

func TestPrefixAndUnsubscribe(t *testing.T) {
	b := NewMemory()
	var all, posts int
	b.Subscribe("", func(Event) { all++ })
	unsub := b.Subscribe("post.", func(Event) { posts++ })

	b.Publish(Event{Type: "post.approved"})
	b.Publish(Event{Type: "app.started"})
	unsub()
	b.Publish(Event{Type: "post.vetoed"})

	if all != 3 {
		t.Fatalf("all = %d, want 3", all)
	}
	if posts != 1 {
		t.Fatalf("posts = %d, want 1", posts)
	}
}
