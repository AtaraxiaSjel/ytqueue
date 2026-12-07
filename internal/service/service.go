// Package service implements queue use-cases on top of the store.
package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/ataraxia/ytqueue/internal/config"
	"github.com/ataraxia/ytqueue/internal/store"
	"github.com/ataraxia/ytqueue/internal/yt"
)

var ErrQueueNotFound = errors.New("queue not found")

type QueueSummary struct {
	ID      string
	Label   string
	Pending int
	Recent  int
}

type Snapshot struct {
	ID     string
	Label  string
	Queues []QueueSummary
	Items  []store.Item
	Recent []store.Item
}

type AddResult struct {
	Item        store.Item
	Duplicate   bool
	Reactivated bool
	Warning     string
}

type Service struct {
	st          *store.Store
	broker      *Broker
	recentLimit int
	client      *http.Client
	queues      []config.Queue
	queueLabels map[string]string
	queueIDs    []string
}

func NewService(st *store.Store, b *Broker, queues []config.Queue, recentLimit int, client *http.Client) *Service {
	if client == nil {
		client = http.DefaultClient
	}
	s := &Service{
		st:          st,
		broker:      b,
		recentLimit: recentLimit,
		client:      client,
		queues:      append([]config.Queue(nil), queues...),
		queueLabels: make(map[string]string, len(queues)),
		queueIDs:    make([]string, 0, len(queues)),
	}
	for _, q := range queues {
		s.queueLabels[q.ID] = q.Label
		s.queueIDs = append(s.queueIDs, q.ID)
	}
	return s
}

func (s *Service) Snapshot(ctx context.Context, queueID string) (Snapshot, error) {
	if err := s.requireQueue(queueID); err != nil {
		return Snapshot{}, err
	}
	return s.buildSnapshot(ctx, queueID)
}

func (s *Service) Ping(ctx context.Context) error {
	return s.st.Ping(ctx)
}

func (s *Service) Queues(ctx context.Context) ([]QueueSummary, error) {
	counts, err := s.st.Counts(ctx, s.queueIDs)
	if err != nil {
		return nil, fmt.Errorf("read queue counts: %w", err)
	}

	summaries := make([]QueueSummary, 0, len(s.queues))
	for _, q := range s.queues {
		c := counts[q.ID]
		summaries = append(summaries, QueueSummary{
			ID:      q.ID,
			Label:   q.Label,
			Pending: c.Pending,
			Recent:  c.Recent,
		})
	}
	return summaries, nil
}

func (s *Service) Add(ctx context.Context, queueID, rawURL string) (AddResult, Snapshot, error) {
	if err := s.requireQueue(queueID); err != nil {
		return AddResult{}, Snapshot{}, err
	}
	video, err := yt.ParseURL(rawURL)
	if err != nil {
		return AddResult{}, Snapshot{}, fmt.Errorf("parse video URL: %w", err)
	}

	// Metadata is resolved before the store call: the store must not do
	// network I/O inside its transaction.
	title := "YouTube " + video.ID
	author := ""
	thumbnailURL := "https://i.ytimg.com/vi/" + video.ID + "/hqdefault.jpg"
	warning := ""
	if meta, err := yt.FetchOEmbed(ctx, s.client, video.ID); err == nil {
		title = meta.Title
		author = meta.AuthorName
		thumbnailURL = meta.ThumbnailURL
	} else {
		warning = "metadata_unavailable"
	}

	item, duplicate, reactivated, err := s.st.Add(ctx, store.ItemInput{
		QueueID:      queueID,
		VideoID:      video.ID,
		Title:        title,
		Author:       author,
		ThumbnailURL: thumbnailURL,
		IsShort:      video.IsShort,
		StartSeconds: video.StartSeconds,
	})
	if err != nil {
		return AddResult{}, Snapshot{}, err
	}

	snap, err := s.publish(ctx, queueID)
	if err != nil {
		return AddResult{}, Snapshot{}, err
	}
	return AddResult{
		Item:        item,
		Duplicate:   duplicate,
		Reactivated: reactivated,
		Warning:     warning,
	}, snap, nil
}

func (s *Service) MarkWatched(ctx context.Context, queueID string, itemID int64, reason string) (store.Item, Snapshot, error) {
	if err := s.requireQueue(queueID); err != nil {
		return store.Item{}, Snapshot{}, err
	}
	item, err := s.st.MarkWatched(ctx, queueID, itemID, reason)
	if err != nil {
		return store.Item{}, Snapshot{}, err
	}
	return s.afterMutation(ctx, queueID, item)
}

func (s *Service) Return(ctx context.Context, queueID string, itemID int64) (store.Item, Snapshot, error) {
	if err := s.requireQueue(queueID); err != nil {
		return store.Item{}, Snapshot{}, err
	}
	item, err := s.st.Return(ctx, queueID, itemID)
	if err != nil {
		return store.Item{}, Snapshot{}, err
	}
	return s.afterMutation(ctx, queueID, item)
}

func (s *Service) Defer(ctx context.Context, queueID string, itemID int64) (store.Item, Snapshot, error) {
	if err := s.requireQueue(queueID); err != nil {
		return store.Item{}, Snapshot{}, err
	}
	item, err := s.st.Defer(ctx, queueID, itemID)
	if err != nil {
		return store.Item{}, Snapshot{}, err
	}
	return s.afterMutation(ctx, queueID, item)
}

func (s *Service) Forget(ctx context.Context, queueID string, itemID int64) (Snapshot, error) {
	if err := s.requireQueue(queueID); err != nil {
		return Snapshot{}, err
	}
	if err := s.st.Forget(ctx, queueID, itemID); err != nil {
		return Snapshot{}, err
	}
	return s.publish(ctx, queueID)
}

// Subscribe returns no channel for an unknown queue: handlers reject those
// with a 404 before subscribing, so there is no error path here.
func (s *Service) Subscribe(queueID string) (<-chan Snapshot, func()) {
	if _, ok := s.queueLabels[queueID]; !ok {
		return nil, func() {}
	}
	return s.broker.Subscribe(queueID)
}

func (s *Service) requireQueue(queueID string) error {
	if _, ok := s.queueLabels[queueID]; !ok {
		return fmt.Errorf("%w: %q", ErrQueueNotFound, queueID)
	}
	return nil
}

func (s *Service) afterMutation(ctx context.Context, queueID string, item store.Item) (store.Item, Snapshot, error) {
	snap, err := s.publish(ctx, queueID)
	if err != nil {
		return store.Item{}, Snapshot{}, err
	}
	return item, snap, nil
}

// publish reads the committed state and fans it out; callers invoke it only
// after the store transaction has committed, so subscribers never see a
// snapshot older than the mutation.
func (s *Service) publish(ctx context.Context, queueID string) (Snapshot, error) {
	snap, err := s.buildSnapshot(ctx, queueID)
	if err != nil {
		return Snapshot{}, err
	}
	s.broker.Publish(queueID, snap)
	return snap, nil
}

func (s *Service) buildSnapshot(ctx context.Context, queueID string) (Snapshot, error) {
	raw, err := s.st.Snapshot(ctx, queueID, s.recentLimit, s.queueIDs)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read snapshot: %w", err)
	}

	summaries := make([]QueueSummary, 0, len(s.queues))
	for _, q := range s.queues {
		counts := raw.Counts[q.ID]
		summaries = append(summaries, QueueSummary{
			ID:      q.ID,
			Label:   q.Label,
			Pending: counts.Pending,
			Recent:  counts.Recent,
		})
	}

	items := raw.Items
	if items == nil {
		items = []store.Item{}
	}
	recent := raw.Recent
	if recent == nil {
		recent = []store.Item{}
	}

	return Snapshot{
		ID:     queueID,
		Label:  s.queueLabels[queueID],
		Queues: summaries,
		Items:  items,
		Recent: recent,
	}, nil
}
