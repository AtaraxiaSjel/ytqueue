package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testVideoID = "dQw4w9WgXcQ"

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func seedPending(db execer, queueID, videoID string, position int64) error {
	_, err := db.Exec(`
INSERT INTO queue_items (queue_id, video_id, title, thumbnail_url, state, position, added_at)
VALUES (?, ?, 'Title', 'https://i.ytimg.com/vi/' || ? || '/hqdefault.jpg', 'pending', ?, 1700000000)`,
		queueID, videoID, videoID, position)
	return err
}

func userVersion(db *sql.DB, t *testing.T) int {
	t.Helper()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	return v
}

func TestOpenStoreCreatesSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")

	s, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if err := seedPending(s.db, "sender", testVideoID, 1); err != nil {
		t.Fatalf("seed insert: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	s2, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()

	var count int
	if err := s2.db.QueryRow("SELECT COUNT(*) FROM queue_items").Scan(&count); err != nil {
		t.Fatalf("count after reopen: %v", err)
	}
	if count != 1 {
		t.Fatalf("data lost across reopen: got %d rows, want 1", count)
	}
	if v := userVersion(s2.db, t); v != 1 {
		t.Fatalf("user_version = %d, want 1", v)
	}

	rows, err := s2.db.Query(
		"SELECT name FROM sqlite_master WHERE type = 'index' AND name IN ('idx_queue_items_pending', 'idx_queue_items_recent')")
	if err != nil {
		t.Fatalf("list indexes: %v", err)
	}
	defer rows.Close()
	var indexes []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan index name: %v", err)
		}
		indexes = append(indexes, name)
	}
	if len(indexes) != 2 {
		t.Fatalf("got indexes %v, want both idx_queue_items_pending and idx_queue_items_recent", indexes)
	}
}

func TestOpenStorePragmas(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer s.Close()

	var journal string
	var synchronous, busyTimeout int
	err = s.db.QueryRow("PRAGMA journal_mode").Scan(&journal)
	if err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	err = s.db.QueryRow("PRAGMA synchronous").Scan(&synchronous)
	if err != nil {
		t.Fatalf("synchronous: %v", err)
	}
	err = s.db.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout)
	if err != nil {
		t.Fatalf("busy_timeout: %v", err)
	}
	if journal != "wal" || synchronous != 1 || busyTimeout != 5000 {
		t.Fatalf("pooled connection pragmas: journal=%q synchronous=%d busy_timeout=%d, want wal/1/5000",
			journal, synchronous, busyTimeout)
	}

	if stats := s.db.Stats(); stats.MaxOpenConnections != 1 {
		t.Fatalf("MaxOpenConnections = %d, want 1", stats.MaxOpenConnections)
	}

	// A second sql.Open handle from the same DSN proves the pragmas are
	// connection-scoped by the DSN, not by a one-shot Exec on the pool.
	db2, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "test2.db")))
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer db2.Close()
	if err := db2.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatalf("second handle journal_mode: %v", err)
	}
	if err := db2.QueryRow("PRAGMA synchronous").Scan(&synchronous); err != nil {
		t.Fatalf("second handle synchronous: %v", err)
	}
	if err := db2.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("second handle busy_timeout: %v", err)
	}
	if journal != "wal" || synchronous != 1 || busyTimeout != 5000 {
		t.Fatalf("second handle pragmas: journal=%q synchronous=%d busy_timeout=%d, want wal/1/5000",
			journal, synchronous, busyTimeout)
	}
}

func TestBeginTakesImmediateLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer s.Close()

	tx, err := s.db.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer tx.Rollback()
	if err := seedPending(tx, "sender", testVideoID, 1); err != nil {
		t.Fatalf("insert in tx: %v", err)
	}

	// Short busy_timeout so a held lock surfaces as a fast SQLITE_BUSY
	// instead of a 5s wait: this is what proves the lock is taken at Begin.
	shortBusy := strings.Replace(dsn(path), "busy_timeout(5000)", "busy_timeout(200)", 1)
	db2, err := sql.Open("sqlite", shortBusy)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer db2.Close()

	start := time.Now()
	_, err = db2.Exec("INSERT INTO queue_items (queue_id, video_id, title, thumbnail_url, state, position, added_at) VALUES ('sender', 'aaaaaaaaaaa', 'T', 'u', 'pending', 2, 1)")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("second writer succeeded while an uncommitted immediate transaction held the lock")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "busy") {
		t.Fatalf("expected SQLITE_BUSY, got: %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("second writer blocked for %v, expected a fast busy failure", elapsed)
	}
}

func TestSecondWriterWaitsNotFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer s.Close()

	tx, err := s.db.Begin()
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := seedPending(tx, "sender", testVideoID, 1); err != nil {
		t.Fatalf("insert in tx: %v", err)
	}

	db2, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer db2.Close()

	type result struct {
		err error
		d   time.Duration
	}
	ch := make(chan result, 1)
	go func() {
		start := time.Now()
		_, err := db2.Exec("INSERT INTO queue_items (queue_id, video_id, title, thumbnail_url, state, position, added_at) VALUES ('sender', 'aaaaaaaaaaa', 'T', 'u', 'pending', 2, 1)")
		ch <- result{err, time.Since(start)}
	}()

	time.Sleep(100 * time.Millisecond)
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatalf("second writer failed instead of waiting: %v", r.err)
		}
		if r.d < 90*time.Millisecond {
			t.Fatalf("second writer returned after %v; it should have waited for the commit", r.d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("second writer never returned")
	}

	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM queue_items").Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("got %d rows, want 2", count)
	}
}

func TestOpenStoreRejectsNewerVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")

	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	if _, err := db.Exec("PRAGMA user_version = 2"); err != nil {
		t.Fatalf("set user_version: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("raw close: %v", err)
	}

	_, err = OpenStore(path)
	if err == nil {
		t.Fatal("OpenStore accepted a newer schema version")
	}
	if !strings.Contains(err.Error(), "unsupported schema version 2") {
		t.Fatalf("error should name the version: %v", err)
	}

	// Refusal must leave the database untouched for a possible downgrade path.
	db, err = sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatalf("raw reopen: %v", err)
	}
	defer db.Close()
	if v := userVersion(db, t); v != 2 {
		t.Fatalf("user_version changed to %d after refusal, want untouched 2", v)
	}
}

func TestPing(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if err := s.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Ping(context.Background()); err == nil {
		t.Fatal("Ping succeeded after Close")
	}
}
