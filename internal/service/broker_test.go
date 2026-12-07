package service

import (
	"testing"
	"time"
)

func TestBrokerDropAndUnsubscribe(t *testing.T) {
	b := NewBroker()
	ch, unsubscribe := b.Subscribe("q")

	done := make(chan struct{})
	go func() {
		b.Publish("q", Snapshot{ID: "first"})
		b.Publish("q", Snapshot{ID: "second"})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Publish blocked on a full subscriber channel")
	}

	select {
	case got := <-ch:
		if got.ID != "first" {
			t.Fatalf("retained snapshot = %q, want first", got.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("no snapshot retained")
	}
	select {
	case got := <-ch:
		t.Fatalf("unexpected extra snapshot: %q", got.ID)
	default:
	}

	unsubscribe()
	unsubscribe()

	if _, ok := <-ch; ok {
		t.Fatal("channel is not closed after unsubscribe")
	}

	b.Publish("q", Snapshot{ID: "after"})

	if _, ok := <-ch; ok {
		t.Fatal("publish after unsubscribe delivered on a closed channel")
	}
}
