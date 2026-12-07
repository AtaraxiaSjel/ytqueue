package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// QueueCounts holds per-queue totals for headers and queue lists.
type QueueCounts struct {
	Pending int
	Recent  int
}

// Snapshot is one consistent read of a queue: its pending and recent items,
// plus state counts for every configured queue. Items and Recent are non-nil
// so the JSON layer always emits arrays, never null.
type Snapshot struct {
	Items  []Item
	Recent []Item
	Counts map[string]QueueCounts
}

// Snapshot reads the pending list, the limited recent list, and counts for
// every configured queue in a single transaction. The caller has already
// validated that queueID and queueIDs come from configuration.
func (s *Store) Snapshot(ctx context.Context, queueID string, recentLimit int, queueIDs []string) (Snapshot, error) {
	// SQLite treats a negative LIMIT as unlimited; a non-positive limit here
	// means "no recent rows" instead.
	if recentLimit < 0 {
		recentLimit = 0
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Snapshot{}, fmt.Errorf("begin snapshot: %w", err)
	}
	defer tx.Rollback() // read-only; releases the immediate lock

	items, err := pendingItems(ctx, tx, queueID)
	if err != nil {
		return Snapshot{}, err
	}
	recent, err := recentItems(ctx, tx, queueID, recentLimit)
	if err != nil {
		return Snapshot{}, err
	}
	counts, err := countsInTx(ctx, tx, queueIDs)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Items: items, Recent: recent, Counts: counts}, nil
}

// Counts returns pending/recent totals for every configured queue in one
// query, zeros included.
func (s *Store) Counts(ctx context.Context, queueIDs []string) (map[string]QueueCounts, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin counts: %w", err)
	}
	defer tx.Rollback()
	return countsInTx(ctx, tx, queueIDs)
}

func pendingItems(ctx context.Context, tx *sql.Tx, queueID string) ([]Item, error) {
	rows, err := tx.QueryContext(ctx,
		"SELECT "+itemColumns+" FROM queue_items WHERE queue_id = ? AND state = 'pending' ORDER BY position ASC, id ASC",
		queueID)
	if err != nil {
		return nil, fmt.Errorf("query pending items: %w", err)
	}
	defer rows.Close()
	items := make([]Item, 0)
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, fmt.Errorf("scan pending item: %w", err)
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func recentItems(ctx context.Context, tx *sql.Tx, queueID string, limit int) ([]Item, error) {
	rows, err := tx.QueryContext(ctx,
		"SELECT "+itemColumns+" FROM queue_items WHERE queue_id = ? AND state = 'watched' ORDER BY watched_at DESC, id DESC LIMIT ?",
		queueID, limit)
	if err != nil {
		return nil, fmt.Errorf("query recent items: %w", err)
	}
	defer rows.Close()
	items := make([]Item, 0)
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, fmt.Errorf("scan recent item: %w", err)
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func countsInTx(ctx context.Context, tx *sql.Tx, queueIDs []string) (map[string]QueueCounts, error) {
	counts := make(map[string]QueueCounts, len(queueIDs))
	for _, id := range queueIDs {
		counts[id] = QueueCounts{}
	}
	if len(queueIDs) == 0 {
		return counts, nil
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(queueIDs)), ",")
	args := make([]any, len(queueIDs))
	for i, id := range queueIDs {
		args[i] = id
	}
	rows, err := tx.QueryContext(ctx, `
SELECT queue_id, COALESCE(SUM(state = 'pending'), 0), COALESCE(SUM(state = 'watched'), 0)
FROM queue_items WHERE queue_id IN (`+placeholders+`) GROUP BY queue_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("query counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var c QueueCounts
		if err := rows.Scan(&id, &c.Pending, &c.Recent); err != nil {
			return nil, fmt.Errorf("scan counts: %w", err)
		}
		counts[id] = c
	}
	return counts, rows.Err()
}
