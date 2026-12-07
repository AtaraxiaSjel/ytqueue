package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Add inserts a video or reconciles with its existing row. The outcomes are
// mutually exclusive: a new pending insert, a duplicate of an already pending
// row (returned untouched), or a reactivation of a watched row at the end of
// the pending queue with refreshed metadata.
func (s *Store) Add(ctx context.Context, in ItemInput) (Item, bool, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, false, false, fmt.Errorf("begin add: %w", err)
	}
	defer tx.Rollback() // no-op after Commit

	existing, err := itemByQueueAndVideo(ctx, tx, in.QueueID, in.VideoID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		item, err := insertPending(ctx, tx, in)
		if err != nil {
			return Item{}, false, false, err
		}
		if err := tx.Commit(); err != nil {
			return Item{}, false, false, fmt.Errorf("commit add: %w", err)
		}
		return item, false, false, nil
	case err != nil:
		return Item{}, false, false, fmt.Errorf("lookup existing item: %w", err)
	}

	if existing.State == "pending" {
		// Read-only path: the deferred Rollback just releases the lock.
		return existing, true, false, nil
	}

	// Reactivation: watched rows come back as pending at the end, with the
	// caller's fresh metadata replacing what was stored before.
	pos, err := nextPendingPosition(ctx, tx, in.QueueID)
	if err != nil {
		return Item{}, false, false, fmt.Errorf("next position: %w", err)
	}
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `
UPDATE queue_items
SET title = ?, author = ?, thumbnail_url = ?, is_short = ?, start_seconds = ?,
    state = 'pending', watched_reason = NULL, watched_at = NULL,
    position = ?, added_at = ?
WHERE id = ?`,
		in.Title, in.Author, in.ThumbnailURL, boolToInt(in.IsShort), in.StartSeconds,
		pos, now, existing.ID,
	); err != nil {
		return Item{}, false, false, fmt.Errorf("reactivate item: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Item{}, false, false, fmt.Errorf("commit reactivation: %w", err)
	}

	existing.Title = in.Title
	existing.Author = in.Author
	existing.ThumbnailURL = in.ThumbnailURL
	existing.IsShort = in.IsShort
	existing.StartSeconds = in.StartSeconds
	existing.State = "pending"
	existing.WatchedReason = ""
	existing.WatchedAt = nil
	existing.Position = pos
	existing.AddedAt = now
	return existing, false, true, nil
}

func itemByQueueAndVideo(ctx context.Context, tx *sql.Tx, queueID, videoID string) (Item, error) {
	row := tx.QueryRowContext(ctx,
		"SELECT "+itemColumns+" FROM queue_items WHERE queue_id = ? AND video_id = ?",
		queueID, videoID)
	return scanItem(row)
}

func insertPending(ctx context.Context, tx *sql.Tx, in ItemInput) (Item, error) {
	pos, err := nextPendingPosition(ctx, tx, in.QueueID)
	if err != nil {
		return Item{}, fmt.Errorf("next position: %w", err)
	}
	now := time.Now().Unix()
	res, err := tx.ExecContext(ctx, `
INSERT INTO queue_items (queue_id, video_id, title, author, thumbnail_url, is_short, start_seconds, state, position, added_at)
VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?)`,
		in.QueueID, in.VideoID, in.Title, in.Author, in.ThumbnailURL,
		boolToInt(in.IsShort), in.StartSeconds, pos, now)
	if err != nil {
		return Item{}, fmt.Errorf("insert item: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Item{}, fmt.Errorf("inserted id: %w", err)
	}
	return Item{
		ID:           id,
		QueueID:      in.QueueID,
		VideoID:      in.VideoID,
		Title:        in.Title,
		Author:       in.Author,
		ThumbnailURL: in.ThumbnailURL,
		IsShort:      in.IsShort,
		StartSeconds: in.StartSeconds,
		State:        "pending",
		Position:     pos,
		AddedAt:      now,
	}, nil
}

func nextPendingPosition(ctx context.Context, tx *sql.Tx, queueID string) (int64, error) {
	var pos int64
	err := tx.QueryRowContext(ctx, `
SELECT COALESCE(MAX(position), 0) + 1 FROM queue_items
WHERE queue_id = ? AND state = 'pending'`, queueID).Scan(&pos)
	return pos, err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
