package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var (
	ErrItemNotFound  = errors.New("item not found")
	ErrNotPending    = errors.New("item is not pending")
	ErrNotWatched    = errors.New("item is not watched")
	ErrInvalidReason = errors.New("reason must be ended or skipped")
)

// MarkWatched moves a pending item to watched. Re-marking a watched item is
// idempotent: the stored reason and time are returned untouched.
func (s *Store) MarkWatched(ctx context.Context, queueID string, itemID int64, reason string) (Item, error) {
	if reason != "ended" && reason != "skipped" {
		return Item{}, ErrInvalidReason
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, fmt.Errorf("begin mark watched: %w", err)
	}
	defer tx.Rollback()

	it, err := itemByID(ctx, tx, queueID, itemID)
	if err != nil {
		return Item{}, err
	}
	if it.State == "watched" {
		return it, nil
	}

	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `
UPDATE queue_items SET state = 'watched', watched_reason = ?, watched_at = ? WHERE id = ?`,
		reason, now, itemID); err != nil {
		return Item{}, fmt.Errorf("mark watched: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Item{}, fmt.Errorf("commit mark watched: %w", err)
	}

	it.State = "watched"
	it.WatchedReason = reason
	watchedAt := now
	it.WatchedAt = &watchedAt
	return it, nil
}

// Return brings a watched item back as pending at the front of the queue.
// Positions may go negative: an empty pending queue yields -1, which still
// sorts before any real head.
func (s *Store) Return(ctx context.Context, queueID string, itemID int64) (Item, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, fmt.Errorf("begin return: %w", err)
	}
	defer tx.Rollback()

	it, err := itemByID(ctx, tx, queueID, itemID)
	if err != nil {
		return Item{}, err
	}
	if it.State != "watched" {
		return Item{}, ErrNotWatched
	}

	var front int64
	err = tx.QueryRowContext(ctx, `
SELECT COALESCE((SELECT MIN(position) FROM queue_items WHERE queue_id = ? AND state = 'pending'), 0) - 1`,
		queueID).Scan(&front)
	if err != nil {
		return Item{}, fmt.Errorf("front position: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE queue_items
SET state = 'pending', watched_reason = NULL, watched_at = NULL, position = ?
WHERE id = ?`, front, itemID); err != nil {
		return Item{}, fmt.Errorf("return item: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Item{}, fmt.Errorf("commit return: %w", err)
	}

	it.State = "pending"
	it.WatchedReason = ""
	it.WatchedAt = nil
	it.Position = front
	return it, nil
}

// Defer moves a pending item to the end of the queue.
func (s *Store) Defer(ctx context.Context, queueID string, itemID int64) (Item, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, fmt.Errorf("begin defer: %w", err)
	}
	defer tx.Rollback()

	it, err := itemByID(ctx, tx, queueID, itemID)
	if err != nil {
		return Item{}, err
	}
	if it.State != "pending" {
		return Item{}, ErrNotPending
	}

	pos, err := nextPendingPosition(ctx, tx, queueID)
	if err != nil {
		return Item{}, fmt.Errorf("end position: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE queue_items SET position = ? WHERE id = ?`, pos, itemID); err != nil {
		return Item{}, fmt.Errorf("defer item: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Item{}, fmt.Errorf("commit defer: %w", err)
	}

	it.Position = pos
	return it, nil
}

// Forget hard-deletes a watched item. Pending items must be marked watched
// first; they are never removed from the UI by deletion.
func (s *Store) Forget(ctx context.Context, queueID string, itemID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin forget: %w", err)
	}
	defer tx.Rollback()

	it, err := itemByID(ctx, tx, queueID, itemID)
	if err != nil {
		return err
	}
	if it.State != "watched" {
		return ErrNotPending
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM queue_items WHERE id = ?`, itemID); err != nil {
		return fmt.Errorf("forget item: %w", err)
	}
	return tx.Commit()
}

func itemByID(ctx context.Context, tx *sql.Tx, queueID string, itemID int64) (Item, error) {
	row := tx.QueryRowContext(ctx,
		"SELECT "+itemColumns+" FROM queue_items WHERE id = ? AND queue_id = ?",
		itemID, queueID)
	it, err := scanItem(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, ErrItemNotFound
	}
	if err != nil {
		return Item{}, fmt.Errorf("load item: %w", err)
	}
	return it, nil
}
