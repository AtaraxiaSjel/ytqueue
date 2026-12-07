package store

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func testInput(queueID, videoID, title string, isShort bool, startSeconds int) ItemInput {
	return ItemInput{
		QueueID:      queueID,
		VideoID:      videoID,
		Title:        title,
		Author:       "Author",
		ThumbnailURL: "https://i.ytimg.com/vi/" + videoID + "/hqdefault.jpg",
		IsShort:      isShort,
		StartSeconds: startSeconds,
	}
}

func seedWatched(t *testing.T, s *Store, queueID, videoID string) {
	t.Helper()
	if err := seedPending(s.db, queueID, videoID, 1); err != nil {
		t.Fatalf("seed insert: %v", err)
	}
	if _, err := s.db.Exec(`
UPDATE queue_items SET state = 'watched', watched_reason = 'ended', watched_at = ?
WHERE queue_id = ? AND video_id = ?`, int64(1700000000), queueID, videoID); err != nil {
		t.Fatalf("seed watched: %v", err)
	}
}

func storedItem(t *testing.T, s *Store, queueID, videoID string) Item {
	t.Helper()
	it, err := scanItem(s.db.QueryRow(
		"SELECT "+itemColumns+" FROM queue_items WHERE queue_id = ? AND video_id = ?",
		queueID, videoID))
	if err != nil {
		t.Fatalf("load stored item: %v", err)
	}
	return it
}

func TestAddNewInsertsPendingAtEnd(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	first, dup, react, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "First", false, 0))
	if err != nil {
		t.Fatalf("add first: %v", err)
	}
	if dup || react {
		t.Fatalf("fresh add: duplicate=%v reactivated=%v, want false/false", dup, react)
	}
	if first.Position != 1 || first.State != "pending" || first.ID == 0 {
		t.Fatalf("first item: position=%d state=%q id=%d", first.Position, first.State, first.ID)
	}
	if first.WatchedAt != nil || first.WatchedReason != "" {
		t.Fatalf("pending item has watched fields: watched_at=%v reason=%q", first.WatchedAt, first.WatchedReason)
	}

	second, _, _, err := s.Add(ctx, testInput("sender", "BBBBBBBBBBB", "Short clip", true, 90))
	if err != nil {
		t.Fatalf("add second: %v", err)
	}
	if second.Position != 2 {
		t.Fatalf("second position = %d, want 2", second.Position)
	}
	stored := storedItem(t, s, "sender", "BBBBBBBBBBB")
	if !stored.IsShort || stored.StartSeconds != 90 || stored.Title != "Short clip" ||
		stored.Author != "Author" || stored.ThumbnailURL != "https://i.ytimg.com/vi/BBBBBBBBBBB/hqdefault.jpg" {
		t.Fatalf("metadata did not round-trip: %+v", stored)
	}
}

func TestAddDuplicatePendingUnchanged(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	first, _, _, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "Original", false, 0))
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	// Pin added_at to a distinguishable value; a re-add must not touch it.
	if _, err := s.db.Exec(`UPDATE queue_items SET added_at = 100 WHERE id = ?`, first.ID); err != nil {
		t.Fatalf("pin added_at: %v", err)
	}

	got, dup, react, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "Changed title", true, 120))
	if err != nil {
		t.Fatalf("re-add: %v", err)
	}
	if !dup || react {
		t.Fatalf("re-add: duplicate=%v reactivated=%v, want true/false", dup, react)
	}
	if got.Title != "Original" || got.StartSeconds != 0 || got.IsShort || got.Position != 1 || got.AddedAt != 100 {
		t.Fatalf("duplicate returned mutated item: %+v", got)
	}
	if stored := storedItem(t, s, "sender", "AAAAAAAAAAA"); stored.Title != "Original" || stored.AddedAt != 100 {
		t.Fatalf("duplicate mutated stored row: %+v", stored)
	}
}

func TestAddReactivatesWatched(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	if _, _, _, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "Head", false, 0)); err != nil {
		t.Fatalf("add head: %v", err)
	}
	seedWatched(t, s, "sender", "BBBBBBBBBBB")
	before := time.Now().Unix()

	got, dup, react, err := s.Add(ctx, testInput("sender", "BBBBBBBBBBB", "Fresh title", true, 45))
	if err != nil {
		t.Fatalf("re-add watched: %v", err)
	}
	if dup || !react {
		t.Fatalf("re-add watched: duplicate=%v reactivated=%v, want false/true", dup, react)
	}
	if got.Position != 2 {
		t.Fatalf("reactivated position = %d, want 2 (after the pending head)", got.Position)
	}
	if got.State != "pending" || got.WatchedAt != nil || got.WatchedReason != "" {
		t.Fatalf("reactivated state: %+v", got)
	}
	if got.Title != "Fresh title" || !got.IsShort || got.StartSeconds != 45 {
		t.Fatalf("metadata not refreshed: %+v", got)
	}
	if got.AddedAt < before {
		t.Fatalf("added_at not refreshed: %d < seed time %d", got.AddedAt, before)
	}

	stored := storedItem(t, s, "sender", "BBBBBBBBBBB")
	if stored.WatchedAt != nil || stored.WatchedReason != "" || stored.State != "pending" {
		t.Fatalf("stored row still watched: %+v", stored)
	}
	if stored.Title != "Fresh title" || stored.Position != 2 {
		t.Fatalf("stored row not fully reactivated: %+v", stored)
	}
}

func TestAddIntoWatchedOnlyQueue(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	seedWatched(t, s, "sender", "AAAAAAAAAAA")

	got, _, _, err := s.Add(ctx, testInput("sender", "BBBBBBBBBBB", "Only pending", false, 0))
	if err != nil {
		t.Fatalf("add into watched-only queue: %v", err)
	}
	if got.Position != 1 {
		t.Fatalf("position = %d, want 1 when no pending rows exist", got.Position)
	}
}

func TestAddConcurrentSameVideo(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	in := testInput("sender", "AAAAAAAAAAA", "Race", false, 0)

	const workers = 2
	results := make([]struct {
		item Item
		dup  bool
		err  error
	}, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			item, dup, _, err := s.Add(ctx, in)
			results[i].item = item
			results[i].dup = dup
			results[i].err = err
		}()
	}
	wg.Wait()

	var inserts, duplicates int
	for _, r := range results {
		if r.err != nil {
			t.Fatalf("concurrent add errored: %v", r.err)
		}
		if r.dup {
			duplicates++
		} else {
			inserts++
		}
	}
	if inserts != 1 || duplicates != 1 {
		t.Fatalf("got %d inserts and %d duplicates, want 1/1", inserts, duplicates)
	}

	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM queue_items").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("got %d rows, want a single one", count)
	}
}
