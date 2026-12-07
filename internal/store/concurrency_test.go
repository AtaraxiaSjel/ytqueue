package store

import (
	"context"
	"reflect"
	"sync"
	"testing"
)

// TestConcurrentAdd races two adds of different videos in one queue. The
// one-connection pool serializes the transactions; both writes must land,
// with distinct, contiguous positions no matter which goroutine wins.
func TestConcurrentAdd(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	inputs := []ItemInput{
		testInput("sender", "AAAAAAAAAAA", "Left racer", false, 0),
		testInput("sender", "BBBBBBBBBBB", "Right racer", false, 0),
	}
	results := make([]Item, len(inputs))
	errs := make([]error, len(inputs))

	var wg sync.WaitGroup
	for i := range inputs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			item, _, _, err := s.Add(ctx, inputs[i])
			results[i] = item
			errs[i] = err
		}()
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent add %d errored: %v", i, err)
		}
	}

	positions := map[int64]bool{}
	videos := map[string]bool{}
	for i, item := range results {
		if item.Position < 1 || item.Position > int64(len(inputs)) {
			t.Fatalf("add %d got position %d, outside 1..%d", i, item.Position, len(inputs))
		}
		positions[item.Position] = true
		videos[item.VideoID] = true
		if item.State != "pending" {
			t.Fatalf("add %d is %q, want pending", i, item.State)
		}
	}
	if len(positions) != len(inputs) {
		t.Fatalf("positions not unique: %v", positions)
	}
	if len(videos) != len(inputs) {
		t.Fatalf("lost a video: %v", videos)
	}

	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM queue_items").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != len(inputs) {
		t.Fatalf("got %d rows, want %d", count, len(inputs))
	}

	snap, err := s.Snapshot(ctx, "sender", 10, []string{"sender"})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if got := videoIDs(t, snap.Items); !reflect.DeepEqual([]string{"AAAAAAAAAAA", "BBBBBBBBBBB"}, got) &&
		!reflect.DeepEqual([]string{"BBBBBBBBBBB", "AAAAAAAAAAA"}, got) {
		t.Fatalf("pending order after race: %v", got)
	}
}
