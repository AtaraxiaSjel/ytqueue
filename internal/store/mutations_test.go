package store

import (
	"context"
	"errors"
	"testing"
)

func TestMarkWatched(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	head, _, _, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "Head", false, 0))
	if err != nil {
		t.Fatalf("add head: %v", err)
	}
	if _, _, _, err := s.Add(ctx, testInput("sender", "BBBBBBBBBBB", "Tail", false, 0)); err != nil {
		t.Fatalf("add tail: %v", err)
	}

	got, err := s.MarkWatched(ctx, "sender", head.ID, "ended")
	if err != nil {
		t.Fatalf("mark watched: %v", err)
	}
	if got.State != "watched" || got.WatchedReason != "ended" || got.WatchedAt == nil {
		t.Fatalf("watched item: %+v", got)
	}
	stored := storedItem(t, s, "sender", "AAAAAAAAAAA")
	if stored.State != "watched" || stored.WatchedReason != "ended" || stored.WatchedAt == nil {
		t.Fatalf("stored watched item: %+v", stored)
	}

	// Pin the time, then re-mark with a different reason: idempotency must
	// keep both the original reason and the original time.
	if _, err := s.db.Exec(`UPDATE queue_items SET watched_at = 500 WHERE id = ?`, head.ID); err != nil {
		t.Fatalf("pin watched_at: %v", err)
	}
	again, err := s.MarkWatched(ctx, "sender", head.ID, "skipped")
	if err != nil {
		t.Fatalf("re-mark watched: %v", err)
	}
	if again.WatchedReason != "ended" {
		t.Fatalf("idempotent re-mark overwrote reason: %q", again.WatchedReason)
	}
	if again.WatchedAt == nil || *again.WatchedAt != 500 {
		t.Fatalf("idempotent re-mark overwrote watched_at: %v", again.WatchedAt)
	}
	if stored := storedItem(t, s, "sender", "AAAAAAAAAAA"); stored.WatchedReason != "ended" || *stored.WatchedAt != 500 {
		t.Fatalf("stored row changed by idempotent re-mark: %+v", stored)
	}
}

func TestMarkWatchedInvalidReason(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	item, _, _, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "Head", false, 0))
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if _, err := s.MarkWatched(ctx, "sender", item.ID, "bogus"); !errors.Is(err, ErrInvalidReason) {
		t.Fatalf("want ErrInvalidReason, got %v", err)
	}
	if stored := storedItem(t, s, "sender", "AAAAAAAAAAA"); stored.State != "pending" {
		t.Fatalf("invalid reason mutated the row: %+v", stored)
	}
}

func TestReturnToFrontAndOnlyWatched(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	head, _, _, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "Head", false, 0))
	if err != nil {
		t.Fatalf("add head: %v", err)
	}
	if _, _, _, err := s.Add(ctx, testInput("sender", "BBBBBBBBBBB", "Tail", false, 0)); err != nil {
		t.Fatalf("add tail: %v", err)
	}
	if _, err := s.MarkWatched(ctx, "sender", head.ID, "skipped"); err != nil {
		t.Fatalf("mark watched: %v", err)
	}

	got, err := s.Return(ctx, "sender", head.ID)
	if err != nil {
		t.Fatalf("return: %v", err)
	}
	// The only pending row (the tail) sits at position 2, so the front slot
	// is MIN(pending) - 1 = 1; the returned item must sort ahead of it.
	if got.State != "pending" || got.Position != 1 || got.WatchedAt != nil || got.WatchedReason != "" {
		t.Fatalf("returned item: %+v", got)
	}
	if got.AddedAt != head.AddedAt {
		t.Fatalf("return touched added_at: %d != %d", got.AddedAt, head.AddedAt)
	}
	if stored := storedItem(t, s, "sender", "AAAAAAAAAAA"); stored.Position != 1 || stored.State != "pending" {
		t.Fatalf("stored return: %+v", stored)
	}

	var firstVideo string
	if err := s.db.QueryRow(`
SELECT video_id FROM queue_items WHERE queue_id = 'sender' AND state = 'pending'
ORDER BY position ASC, id ASC LIMIT 1`).Scan(&firstVideo); err != nil {
		t.Fatalf("front query: %v", err)
	}
	if firstVideo != "AAAAAAAAAAA" {
		t.Fatalf("returned item is not at the front: first=%s", firstVideo)
	}

	tail := storedItem(t, s, "sender", "BBBBBBBBBBB")
	if _, err := s.Return(ctx, "sender", tail.ID); !errors.Is(err, ErrNotWatched) {
		t.Fatalf("return on pending: want ErrNotWatched, got %v", err)
	}
}

func TestReturnIntoEmptyQueue(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	seedWatched(t, s, "sender", "AAAAAAAAAAA")
	watched := storedItem(t, s, "sender", "AAAAAAAAAAA")

	got, err := s.Return(ctx, "sender", watched.ID)
	if err != nil {
		t.Fatalf("return into empty queue: %v", err)
	}
	if got.State != "pending" || got.Position != -1 {
		t.Fatalf("want pending at -1, got %+v", got)
	}
	if stored := storedItem(t, s, "sender", "AAAAAAAAAAA"); stored.Position != -1 || stored.State != "pending" {
		t.Fatalf("stored: %+v", stored)
	}
}

func TestDefer(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	first, _, _, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "First", false, 0))
	if err != nil {
		t.Fatalf("add first: %v", err)
	}
	if _, _, _, err := s.Add(ctx, testInput("sender", "BBBBBBBBBBB", "Second", false, 0)); err != nil {
		t.Fatalf("add second: %v", err)
	}
	if _, _, _, err := s.Add(ctx, testInput("sender", "CCCCCCCCCCC", "Third", false, 0)); err != nil {
		t.Fatalf("add third: %v", err)
	}

	got, err := s.Defer(ctx, "sender", first.ID)
	if err != nil {
		t.Fatalf("defer: %v", err)
	}
	if got.Position != 4 {
		t.Fatalf("deferred position = %d, want 4", got.Position)
	}
	if stored := storedItem(t, s, "sender", "AAAAAAAAAAA"); stored.Position != 4 {
		t.Fatalf("stored deferred position: %d", stored.Position)
	}
	if stored := storedItem(t, s, "sender", "BBBBBBBBBBB"); stored.Position != 2 {
		t.Fatalf("second item moved: %+v", stored)
	}
	if stored := storedItem(t, s, "sender", "CCCCCCCCCCC"); stored.Position != 3 {
		t.Fatalf("third item moved: %+v", stored)
	}

	if _, err := s.MarkWatched(ctx, "sender", first.ID, "ended"); err != nil {
		t.Fatalf("mark watched: %v", err)
	}
	if _, err := s.Defer(ctx, "sender", first.ID); !errors.Is(err, ErrNotPending) {
		t.Fatalf("defer watched: want ErrNotPending, got %v", err)
	}
}

func TestForget(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	watched, _, _, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "Watched", false, 0))
	if err != nil {
		t.Fatalf("add watched: %v", err)
	}
	if _, err := s.MarkWatched(ctx, "sender", watched.ID, "ended"); err != nil {
		t.Fatalf("mark watched: %v", err)
	}
	pending, _, _, err := s.Add(ctx, testInput("sender", "BBBBBBBBBBB", "Pending", false, 0))
	if err != nil {
		t.Fatalf("add pending: %v", err)
	}

	if err := s.Forget(ctx, "sender", watched.ID); err != nil {
		t.Fatalf("forget watched: %v", err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM queue_items WHERE video_id = 'AAAAAAAAAAA'`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("watched row survived forget")
	}
	if err := s.Forget(ctx, "sender", watched.ID); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("forget twice: want ErrItemNotFound, got %v", err)
	}

	if err := s.Forget(ctx, "sender", pending.ID); !errors.Is(err, ErrNotPending) {
		t.Fatalf("forget pending: want ErrNotPending, got %v", err)
	}
	if stored := storedItem(t, s, "sender", "BBBBBBBBBBB"); stored.State != "pending" {
		t.Fatalf("pending row altered by failed forget: %+v", stored)
	}
}

func TestMutationsUnknownItem(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	item, _, _, err := s.Add(ctx, testInput("sender", "AAAAAAAAAAA", "Item", false, 0))
	if err != nil {
		t.Fatalf("add: %v", err)
	}

	if _, err := s.MarkWatched(ctx, "sender", 9999, "ended"); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("mark watched missing: %v", err)
	}
	if _, err := s.Return(ctx, "sender", 9999); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("return missing: %v", err)
	}
	if _, err := s.Defer(ctx, "sender", 9999); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("defer missing: %v", err)
	}
	if err := s.Forget(ctx, "sender", 9999); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("forget missing: %v", err)
	}

	// A valid id under the wrong queue id is just as invisible.
	if _, err := s.MarkWatched(ctx, "other", item.ID, "ended"); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("mark watched in other queue: %v", err)
	}
	if _, err := s.Return(ctx, "other", item.ID); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("return in other queue: %v", err)
	}
	if _, err := s.Defer(ctx, "other", item.ID); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("defer in other queue: %v", err)
	}
	if err := s.Forget(ctx, "other", item.ID); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("forget in other queue: %v", err)
	}
}
