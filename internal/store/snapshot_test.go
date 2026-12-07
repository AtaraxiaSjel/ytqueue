package store

import (
	"context"
	"reflect"
	"testing"
)

// seedWatchedAt inserts a row already in the watched state with a pinned
// watched_at, for ordering and limit tests.
func seedWatchedAt(t *testing.T, s *Store, queueID, videoID string, watchedAt int64) {
	t.Helper()
	if err := seedPending(s.db, queueID, videoID, 1); err != nil {
		t.Fatalf("seed insert: %v", err)
	}
	if _, err := s.db.Exec(`
UPDATE queue_items SET state = 'watched', watched_reason = 'ended', watched_at = ?
WHERE queue_id = ? AND video_id = ?`, watchedAt, queueID, videoID); err != nil {
		t.Fatalf("seed watched: %v", err)
	}
}

func videoIDs(t *testing.T, items []Item) []string {
	t.Helper()
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.VideoID
	}
	return ids
}

func TestSnapshotPendingOrdering(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Insertion order (and therefore row id) differs from position order;
	// O4 and O5 tie at position 5 and must break by id ASC.
	seeds := []struct {
		videoID  string
		position int64
	}{
		{"O1AAAAAAAAA", 3},
		{"O2AAAAAAAAA", 1},
		{"O3AAAAAAAAA", 2},
		{"O4AAAAAAAAA", 5},
		{"O5AAAAAAAAA", 5},
	}
	for _, seed := range seeds {
		if err := seedPending(s.db, "sender", seed.videoID, seed.position); err != nil {
			t.Fatalf("seed %s: %v", seed.videoID, err)
		}
	}
	seedWatchedAt(t, s, "sender", "OWAAAAAAAAA", 700)

	snap, err := s.Snapshot(ctx, "sender", 10, []string{"sender"})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	want := []string{"O2AAAAAAAAA", "O3AAAAAAAAA", "O1AAAAAAAAA", "O4AAAAAAAAA", "O5AAAAAAAAA"}
	if got := videoIDs(t, snap.Items); !reflect.DeepEqual(got, want) {
		t.Fatalf("pending order: got %v, want %v", got, want)
	}
	for _, it := range snap.Items {
		if it.State != "pending" {
			t.Fatalf("watched row %s leaked into items", it.VideoID)
		}
	}
}

func TestSnapshotRecentOrderAndLimit(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	for i := 1; i <= 8; i++ {
		videoID := string(rune('0'+i)) + "RAAAAAAAAA"[:10]
		watchedAt := int64(100 * i)
		if i >= 7 {
			watchedAt = 700 // R7 and R8 tie; higher id first
		}
		seedWatchedAt(t, s, "sender", videoID, watchedAt)
	}

	snap, err := s.Snapshot(ctx, "sender", 3, []string{"sender"})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	want := []string{"8RAAAAAAAAA", "7RAAAAAAAAA", "6RAAAAAAAAA"}
	if got := videoIDs(t, snap.Recent); !reflect.DeepEqual(got, want) {
		t.Fatalf("limited recent order: got %v, want %v", got, want)
	}

	full, err := s.Snapshot(ctx, "sender", 10, []string{"sender"})
	if err != nil {
		t.Fatalf("full snapshot: %v", err)
	}
	if len(full.Recent) != 8 {
		t.Fatalf("full recent: got %d rows, want 8", len(full.Recent))
	}
	if full.Recent[0].VideoID != "8RAAAAAAAAA" || full.Recent[7].VideoID != "1RAAAAAAAAA" {
		t.Fatalf("full recent order: %v", videoIDs(t, full.Recent))
	}
}

func TestSnapshotCountsBothQueues(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	for _, videoID := range []string{"M1AAAAAAAAA", "M2AAAAAAAAA"} {
		if err := seedPending(s.db, "sender", videoID, 1); err != nil {
			t.Fatalf("seed sender pending: %v", err)
		}
	}
	seedWatchedAt(t, s, "sender", "MWAAAAAAAAA", 100)
	if err := seedPending(s.db, "viewer", "E1AAAAAAAAA", 1); err != nil {
		t.Fatalf("seed viewer pending: %v", err)
	}
	seedWatchedAt(t, s, "viewer", "EWAAAAAAAAA", 100)
	seedWatchedAt(t, s, "viewer", "EW2AAAAAAAA", 200)

	snap, err := s.Snapshot(ctx, "sender", 5, []string{"sender", "viewer", "other"})
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	wantCounts := map[string]QueueCounts{
		"sender":   {Pending: 2, Recent: 1},
		"viewer":    {Pending: 1, Recent: 2},
		"other": {Pending: 0, Recent: 0},
	}
	if !reflect.DeepEqual(snap.Counts, wantCounts) {
		t.Fatalf("counts: got %+v, want %+v", snap.Counts, wantCounts)
	}
}

func TestCountsStandalone(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if err := seedPending(s.db, "sender", "M1AAAAAAAAA", 1); err != nil {
		t.Fatalf("seed: %v", err)
	}
	seedWatchedAt(t, s, "sender", "MWAAAAAAAAA", 100)
	seedWatchedAt(t, s, "viewer", "EWAAAAAAAAA", 100)

	counts, err := s.Counts(ctx, []string{"sender", "viewer", "ghost"})
	if err != nil {
		t.Fatalf("counts: %v", err)
	}
	want := map[string]QueueCounts{
		"sender":   {Pending: 1, Recent: 1},
		"viewer":    {Pending: 0, Recent: 1},
		"ghost": {Pending: 0, Recent: 0},
	}
	if !reflect.DeepEqual(counts, want) {
		t.Fatalf("counts: got %+v, want %+v", counts, want)
	}

	empty, err := s.Counts(ctx, nil)
	if err != nil {
		t.Fatalf("empty counts: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("counts for no queues: %#v", empty)
	}
}

func TestSnapshotEmptyQueue(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	snap, err := s.Snapshot(ctx, "ghost", 10, []string{"sender", "viewer"})
	if err != nil {
		t.Fatalf("snapshot of empty queue: %v", err)
	}
	if snap.Items == nil || len(snap.Items) != 0 {
		t.Fatalf("items for empty queue: %#v", snap.Items)
	}
	if snap.Recent == nil || len(snap.Recent) != 0 {
		t.Fatalf("recent for empty queue: %#v", snap.Recent)
	}
	if !reflect.DeepEqual(snap.Counts, map[string]QueueCounts{"sender": {}, "viewer": {}}) {
		t.Fatalf("counts for empty queues: %+v", snap.Counts)
	}
}

func TestSnapshotRecentLimitClamp(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	for i, watchedAt := range []int64{300, 200, 100} {
		videoID := string(rune('0'+i+1)) + "CAAAAAAAAA"[:10]
		seedWatchedAt(t, s, "sender", videoID, watchedAt)
	}
	if err := seedPending(s.db, "sender", "CPAAAAAAAAA", 1); err != nil {
		t.Fatalf("seed pending: %v", err)
	}

	for _, limit := range []int{0, -5} {
		snap, err := s.Snapshot(ctx, "sender", limit, []string{"sender"})
		if err != nil {
			t.Fatalf("snapshot with limit %d: %v", limit, err)
		}
		if len(snap.Recent) != 0 {
			t.Fatalf("limit %d: got %d recent rows, want 0", limit, len(snap.Recent))
		}
		if len(snap.Items) != 1 {
			t.Fatalf("limit %d: pending list affected: %v", limit, videoIDs(t, snap.Items))
		}
	}

	one, err := s.Snapshot(ctx, "sender", 1, []string{"sender"})
	if err != nil {
		t.Fatalf("snapshot with limit 1: %v", err)
	}
	if got := videoIDs(t, one.Recent); !reflect.DeepEqual(got, []string{"1CAAAAAAAAA"}) {
		t.Fatalf("limit 1 recent: %v", got)
	}
}
