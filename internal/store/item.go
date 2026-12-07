package store

import "database/sql"

// Item is one row of queue_items as handed to the service layer.
type Item struct {
	ID            int64
	QueueID       string
	VideoID       string
	Title         string
	Author        string
	ThumbnailURL  string
	IsShort       bool
	StartSeconds  int
	State         string
	WatchedReason string
	Position      int64
	AddedAt       int64
	WatchedAt     *int64
}

// ItemInput carries already-resolved metadata for one add. The caller parses
// the URL and fetches metadata before entering the store transaction; the store
// never does I/O beyond SQLite inside it.
type ItemInput struct {
	QueueID      string
	VideoID      string
	Title        string
	Author       string
	ThumbnailURL string
	IsShort      bool
	StartSeconds int
}

const itemColumns = `id, queue_id, video_id, title, author, thumbnail_url, is_short, start_seconds, state, watched_reason, position, added_at, watched_at`

type scanner interface {
	Scan(dest ...any) error
}

func scanItem(row scanner) (Item, error) {
	var (
		it            Item
		isShort       int
		watchedReason sql.NullString
		watchedAt     sql.NullInt64
	)
	err := row.Scan(
		&it.ID, &it.QueueID, &it.VideoID, &it.Title, &it.Author, &it.ThumbnailURL,
		&isShort, &it.StartSeconds, &it.State, &watchedReason,
		&it.Position, &it.AddedAt, &watchedAt,
	)
	if err != nil {
		return Item{}, err
	}
	it.IsShort = isShort != 0
	it.WatchedReason = watchedReason.String
	if watchedAt.Valid {
		v := watchedAt.Int64
		it.WatchedAt = &v
	}
	return it, nil
}
