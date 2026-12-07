// Package store persists the queue on SQLite.
package store

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

// All pragmas live in the DSN so every pooled connection gets them; a
// one-shot db.Exec("PRAGMA …") would only configure one arbitrary connection.
// _txlock=immediate makes every Begin a BEGIN IMMEDIATE, so writers take the
// reserved lock up front and never hit SQLITE_BUSY_SNAPSHOT mid-transaction.
func dsn(path string) string {
	return "file:" + path +
		"?_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=busy_timeout(5000)" +
		"&_txlock=immediate"
}

const createTableSQL = `
CREATE TABLE IF NOT EXISTS queue_items (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    queue_id       TEXT NOT NULL CHECK (length(queue_id) BETWEEN 1 AND 32),
    video_id       TEXT NOT NULL CHECK (length(video_id) = 11),
    title          TEXT NOT NULL,
    author         TEXT NOT NULL DEFAULT '',
    thumbnail_url  TEXT NOT NULL,
    is_short       INTEGER NOT NULL DEFAULT 0 CHECK (is_short IN (0, 1)),
    start_seconds  INTEGER NOT NULL DEFAULT 0 CHECK (start_seconds >= 0),
    state          TEXT NOT NULL CHECK (state IN ('pending', 'watched')),
    watched_reason TEXT CHECK (watched_reason IN ('ended', 'skipped')),
    position       INTEGER NOT NULL,
    added_at       INTEGER NOT NULL,
    watched_at     INTEGER,
    UNIQUE (queue_id, video_id),
    CHECK (
        (state = 'pending' AND watched_at IS NULL AND watched_reason IS NULL)
        OR
        (state = 'watched' AND watched_at IS NOT NULL AND watched_reason IS NOT NULL)
    )
)`

const createPendingIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_queue_items_pending
    ON queue_items(queue_id, state, position)`

const createRecentIndexSQL = `
CREATE INDEX IF NOT EXISTS idx_queue_items_recent
    ON queue_items(queue_id, state, watched_at DESC)`

// Store is a single-connection SQLite pool; the cap serializes writers and
// makes BEGIN IMMEDIATE effective.
type Store struct {
	db *sql.DB
}

func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	switch version {
	case 0:
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("begin migration: %w", err)
		}
		stmts := []string{
			createTableSQL,
			createPendingIndexSQL,
			createRecentIndexSQL,
			"PRAGMA user_version = 1",
		}
		for _, stmt := range stmts {
			if _, err := tx.Exec(stmt); err != nil {
				tx.Rollback()
				return fmt.Errorf("apply schema version 1: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration: %w", err)
		}
		return nil
	case schemaVersion:
		return nil
	default:
		return fmt.Errorf("unsupported schema version %d (supported: %d); refusing to start", version, schemaVersion)
	}
}
