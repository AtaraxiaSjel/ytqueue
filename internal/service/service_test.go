package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ataraxia/ytqueue/internal/config"
	"github.com/ataraxia/ytqueue/internal/store"
	"github.com/ataraxia/ytqueue/internal/yt"
)

const (
	videoID1 = "dQw4w9WgXcQ"
	videoID2 = "abcdefghijk"
	url1     = "https://www.youtube.com/watch?v=" + videoID1
	url2     = "https://youtu.be/" + videoID2
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func oembedClient(title, author string) *http.Client {
	body := fmt.Sprintf(`{"title":%q,"author_name":%q,"thumbnail_url":%q}`,
		title, author, "https://i.ytimg.com/vi/"+videoID1+"/hqdefault.jpg")
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})}
}

func failingOEmbedClient() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network unavailable")
	})}
}

func newTestService(t *testing.T, client *http.Client) (*Service, *store.Store, *Broker) {
	t.Helper()
	st, err := store.OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	b := NewBroker()
	queues := []config.Queue{{ID: "sender", Label: "Sender"}, {ID: "viewer", Label: "Viewer"}}
	return NewService(st, b, queues, 20, client), st, b
}

func mustSnapshot(t *testing.T, svc *Service, queueID string) Snapshot {
	t.Helper()
	snap, err := svc.Snapshot(context.Background(), queueID)
	if err != nil {
		t.Fatalf("Snapshot(%q): %v", queueID, err)
	}
	return snap
}

func nextSnapshot(t *testing.T, ch <-chan Snapshot) Snapshot {
	t.Helper()
	select {
	case snap, ok := <-ch:
		if !ok {
			t.Fatal("snapshot channel closed unexpectedly")
		}
		return snap
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for snapshot")
		return Snapshot{}
	}
}

func TestAddFlowsAndCounts(t *testing.T) {
	svc, _, _ := newTestService(t, oembedClient("First Video", "Some Author"))
	ctx := context.Background()

	res, snap, err := svc.Add(ctx, "sender", url1)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if res.Duplicate || res.Reactivated {
		t.Fatalf("Add flags = duplicate %v, reactivated %v; want both false", res.Duplicate, res.Reactivated)
	}
	if res.Warning != "" {
		t.Fatalf("Add warning = %q, want empty", res.Warning)
	}
	if res.Item.Title != "First Video" || res.Item.Author != "Some Author" {
		t.Fatalf("Add item metadata = (%q, %q), want oEmbed values", res.Item.Title, res.Item.Author)
	}
	if res.Item.VideoID != videoID1 || res.Item.State != "pending" {
		t.Fatalf("Add item = %+v, want pending %s", res.Item, videoID1)
	}

	if snap.ID != "sender" || snap.Label != "Sender" {
		t.Fatalf("snapshot identity = (%q, %q), want (sender, Sender)", snap.ID, snap.Label)
	}
	wantQueues := []QueueSummary{
		{ID: "sender", Label: "Sender", Pending: 1},
		{ID: "viewer", Label: "Viewer"},
	}
	if !reflect.DeepEqual(snap.Queues, wantQueues) {
		t.Fatalf("snapshot queues = %+v, want %+v", snap.Queues, wantQueues)
	}
	if len(snap.Items) != 1 || snap.Items[0].ID != res.Item.ID {
		t.Fatalf("snapshot items = %+v, want the added item", snap.Items)
	}
	if len(snap.Recent) != 0 {
		t.Fatalf("snapshot recent = %+v, want empty", snap.Recent)
	}

	dupRes, dupSnap, err := svc.Add(ctx, "sender", url1)
	if err != nil {
		t.Fatalf("duplicate Add: %v", err)
	}
	if !dupRes.Duplicate || dupRes.Reactivated {
		t.Fatalf("duplicate flags = duplicate %v, reactivated %v; want true, false", dupRes.Duplicate, dupRes.Reactivated)
	}
	if dupRes.Item != res.Item {
		t.Fatalf("duplicate item = %+v, want unchanged %+v", dupRes.Item, res.Item)
	}
	if dupSnap.Queues[0].Pending != 1 || dupSnap.Queues[0].Recent != 0 {
		t.Fatalf("duplicate counts = %+v, want pending 1 recent 0", dupSnap.Queues[0])
	}

	watched, _, err := svc.MarkWatched(ctx, "sender", res.Item.ID, "ended")
	if err != nil {
		t.Fatalf("MarkWatched: %v", err)
	}
	if watched.State != "watched" {
		t.Fatalf("watched state = %q, want watched", watched.State)
	}

	reactRes, reactSnap, err := svc.Add(ctx, "sender", url1)
	if err != nil {
		t.Fatalf("reactivating Add: %v", err)
	}
	if reactRes.Reactivated != true || reactRes.Duplicate {
		t.Fatalf("reactivation flags = duplicate %v, reactivated %v; want false, true", reactRes.Duplicate, reactRes.Reactivated)
	}
	if reactRes.Item.ID != res.Item.ID || reactRes.Item.State != "pending" {
		t.Fatalf("reactivated item = %+v, want original ID %d as pending", reactRes.Item, res.Item.ID)
	}
	if reactSnap.Queues[0].Pending != 1 || reactSnap.Queues[0].Recent != 0 {
		t.Fatalf("reactivation counts = %+v, want pending 1 recent 0", reactSnap.Queues[0])
	}
}

func TestAddWarningFallback(t *testing.T) {
	svc, _, _ := newTestService(t, failingOEmbedClient())
	ctx := context.Background()

	res, snap, err := svc.Add(ctx, "sender", url2)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if res.Warning != "metadata_unavailable" {
		t.Fatalf("warning = %q, want metadata_unavailable", res.Warning)
	}
	if res.Item.Title != "YouTube "+videoID2 {
		t.Fatalf("title = %q, want fallback title", res.Item.Title)
	}
	if res.Item.Author != "" {
		t.Fatalf("author = %q, want empty", res.Item.Author)
	}
	wantThumb := "https://i.ytimg.com/vi/" + videoID2 + "/hqdefault.jpg"
	if res.Item.ThumbnailURL != wantThumb {
		t.Fatalf("thumbnail = %q, want %q", res.Item.ThumbnailURL, wantThumb)
	}
	if len(snap.Items) != 1 || snap.Items[0].ID != res.Item.ID {
		t.Fatalf("snapshot items = %+v, want the fallback item", snap.Items)
	}

	badRes, badSnap, err := svc.Add(ctx, "viewer", "https://example.com/watch?v="+videoID1)
	if !errors.Is(err, yt.ErrInvalidURL) {
		t.Fatalf("invalid URL error = %v, want yt.ErrInvalidURL", err)
	}
	if badRes != (AddResult{}) {
		t.Fatalf("invalid URL result = %+v, want zero", badRes)
	}
	if !reflect.DeepEqual(badSnap, Snapshot{}) {
		t.Fatalf("invalid URL snapshot = %+v, want zero", badSnap)
	}

	unknownRes, unknownSnap, err := svc.Add(ctx, "nope", url1)
	if !errors.Is(err, ErrQueueNotFound) {
		t.Fatalf("unknown queue error = %v, want ErrQueueNotFound", err)
	}
	if unknownRes != (AddResult{}) {
		t.Fatalf("unknown queue result = %+v, want zero", unknownRes)
	}
	if !reflect.DeepEqual(unknownSnap, Snapshot{}) {
		t.Fatalf("unknown queue snapshot = %+v, want zero", unknownSnap)
	}

	viewerSnap := mustSnapshot(t, svc, "viewer")
	if len(viewerSnap.Items) != 0 || len(viewerSnap.Recent) != 0 {
		t.Fatalf("viewer snapshot after failed adds = %+v, want empty", viewerSnap)
	}
}

func TestMutations(t *testing.T) {
	svc, st, _ := newTestService(t, oembedClient("unused", ""))
	ctx := context.Background()

	seed := func(videoID, title string) store.Item {
		t.Helper()
		item, duplicate, reactivated, err := st.Add(ctx, store.ItemInput{
			QueueID:      "sender",
			VideoID:      videoID,
			Title:        title,
			ThumbnailURL: "https://i.ytimg.com/vi/" + videoID + "/hqdefault.jpg",
		})
		if err != nil || duplicate || reactivated {
			t.Fatalf("seed %s: item %+v duplicate %v reactivated %v err %v", videoID, item, duplicate, reactivated, err)
		}
		return item
	}
	a := seed("aaaaaaaaaaa", "A")
	b := seed("bbbbbbbbbbb", "B")

	snap := mustSnapshot(t, svc, "sender")
	if len(snap.Items) != 2 || snap.Items[0].ID != a.ID || snap.Items[1].ID != b.ID {
		t.Fatalf("seeded items = %+v, want [%d %d]", snap.Items, a.ID, b.ID)
	}

	watched, snap, err := svc.MarkWatched(ctx, "sender", a.ID, "skipped")
	if err != nil {
		t.Fatalf("MarkWatched: %v", err)
	}
	if watched.State != "watched" || watched.WatchedReason != "skipped" || watched.WatchedAt == nil {
		t.Fatalf("watched item = %+v, want watched/skipped with timestamp", watched)
	}
	if len(snap.Items) != 1 || snap.Items[0].ID != b.ID {
		t.Fatalf("pending after watch = %+v, want [%d]", snap.Items, b.ID)
	}
	if len(snap.Recent) != 1 || snap.Recent[0].ID != a.ID {
		t.Fatalf("recent after watch = %+v, want [%d]", snap.Recent, a.ID)
	}
	watchedAt := *watched.WatchedAt

	again, _, err := svc.MarkWatched(ctx, "sender", a.ID, "ended")
	if err != nil {
		t.Fatalf("idempotent MarkWatched: %v", err)
	}
	if again.WatchedReason != "skipped" {
		t.Fatalf("re-mark reason = %q, want stored skipped", again.WatchedReason)
	}
	if again.WatchedAt == nil || *again.WatchedAt != watchedAt {
		t.Fatalf("re-mark watchedAt = %v, want unchanged %d", again.WatchedAt, watchedAt)
	}

	deferred, snap, err := svc.Defer(ctx, "sender", b.ID)
	if err != nil {
		t.Fatalf("Defer: %v", err)
	}
	if deferred.Position <= b.Position {
		t.Fatalf("deferred position = %d, want > %d", deferred.Position, b.Position)
	}
	if len(snap.Items) != 1 || snap.Items[0].ID != b.ID {
		t.Fatalf("pending after defer = %+v, want [%d]", snap.Items, b.ID)
	}

	returned, snap, err := svc.Return(ctx, "sender", a.ID)
	if err != nil {
		t.Fatalf("Return: %v", err)
	}
	if returned.State != "pending" || returned.WatchedAt != nil || returned.WatchedReason != "" {
		t.Fatalf("returned item = %+v, want clean pending", returned)
	}
	if len(snap.Items) != 2 || snap.Items[0].ID != a.ID || snap.Items[1].ID != b.ID {
		t.Fatalf("pending after return = %+v, want [%d %d]", snap.Items, a.ID, b.ID)
	}
	if returned.Position >= snap.Items[1].Position {
		t.Fatalf("returned position = %d, want before remaining head %d", returned.Position, snap.Items[1].Position)
	}

	// Returning into an empty pending queue puts the item at -1.
	if _, _, err := svc.MarkWatched(ctx, "sender", a.ID, "ended"); err != nil {
		t.Fatalf("MarkWatched a: %v", err)
	}
	if _, _, err := svc.MarkWatched(ctx, "sender", b.ID, "skipped"); err != nil {
		t.Fatalf("MarkWatched b: %v", err)
	}
	emptyReturn, snap, err := svc.Return(ctx, "sender", a.ID)
	if err != nil {
		t.Fatalf("Return into empty queue: %v", err)
	}
	if emptyReturn.Position != -1 {
		t.Fatalf("empty-queue return position = %d, want -1", emptyReturn.Position)
	}
	if len(snap.Items) != 1 || snap.Items[0].ID != a.ID {
		t.Fatalf("pending after empty-queue return = %+v, want [%d]", snap.Items, a.ID)
	}

	forgotSnap, err := svc.Forget(ctx, "sender", b.ID)
	if err != nil {
		t.Fatalf("Forget watched: %v", err)
	}
	if len(forgotSnap.Recent) != 0 {
		t.Fatalf("recent after forget = %+v, want empty", forgotSnap.Recent)
	}
	for _, item := range forgotSnap.Items {
		if item.ID == b.ID {
			t.Fatalf("forgotten item %d still pending", b.ID)
		}
	}

	badSnap, err := svc.Forget(ctx, "sender", a.ID)
	if !errors.Is(err, store.ErrNotPending) {
		t.Fatalf("Forget pending error = %v, want store.ErrNotPending", err)
	}
	if !reflect.DeepEqual(badSnap, Snapshot{}) {
		t.Fatalf("Forget pending snapshot = %+v, want zero", badSnap)
	}
}

func TestMutationsPublish(t *testing.T) {
	svc, _, _ := newTestService(t, oembedClient("Published", "Author"))
	ctx := context.Background()

	ch, unsubscribe := svc.Subscribe("sender")
	defer unsubscribe()

	res, addSnap, err := svc.Add(ctx, "sender", url1)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	published := nextSnapshot(t, ch)
	if !reflect.DeepEqual(published, addSnap) {
		t.Fatalf("published add snapshot = %+v, want %+v", published, addSnap)
	}
	if len(published.Items) != 1 || published.Items[0].ID != res.Item.ID {
		t.Fatalf("published add items = %+v, want [%d]", published.Items, res.Item.ID)
	}

	_, watchedSnap, err := svc.MarkWatched(ctx, "sender", res.Item.ID, "ended")
	if err != nil {
		t.Fatalf("MarkWatched: %v", err)
	}
	published = nextSnapshot(t, ch)
	if !reflect.DeepEqual(published, watchedSnap) {
		t.Fatalf("published watched snapshot = %+v, want %+v", published, watchedSnap)
	}
	if len(published.Items) != 0 || len(published.Recent) != 1 || published.Recent[0].ID != res.Item.ID {
		t.Fatalf("published watched state = %+v, want item in recent", published)
	}

	_, returnSnap, err := svc.Return(ctx, "sender", res.Item.ID)
	if err != nil {
		t.Fatalf("Return: %v", err)
	}
	published = nextSnapshot(t, ch)
	if !reflect.DeepEqual(published, returnSnap) {
		t.Fatalf("published return snapshot = %+v, want %+v", published, returnSnap)
	}
	if len(published.Items) != 1 || len(published.Recent) != 0 {
		t.Fatalf("published return state = %+v, want one pending", published)
	}

	deferred, deferSnap, err := svc.Defer(ctx, "sender", res.Item.ID)
	if err != nil {
		t.Fatalf("Defer: %v", err)
	}
	published = nextSnapshot(t, ch)
	if !reflect.DeepEqual(published, deferSnap) {
		t.Fatalf("published defer snapshot = %+v, want %+v", published, deferSnap)
	}
	if len(published.Items) != 1 || published.Items[0].Position != deferred.Position {
		t.Fatalf("published defer state = %+v, want position %d", published.Items, deferred.Position)
	}

	// Forget only accepts watched items, so watch the deferred item first.
	if _, _, err := svc.MarkWatched(ctx, "sender", res.Item.ID, "skipped"); err != nil {
		t.Fatalf("MarkWatched before Forget: %v", err)
	}
	nextSnapshot(t, ch)

	forgetSnap, err := svc.Forget(ctx, "sender", res.Item.ID)
	if err != nil {
		t.Fatalf("Forget: %v", err)
	}
	published = nextSnapshot(t, ch)
	if !reflect.DeepEqual(published, forgetSnap) {
		t.Fatalf("published forget snapshot = %+v, want %+v", published, forgetSnap)
	}
	if len(published.Items) != 0 || len(published.Recent) != 0 {
		t.Fatalf("published forget state = %+v, want empty", published)
	}

	if _, _, err := svc.Add(ctx, "nope", url1); !errors.Is(err, ErrQueueNotFound) {
		t.Fatalf("unknown queue error = %v, want ErrQueueNotFound", err)
	}
	if _, _, err := svc.Add(ctx, "sender", "https://example.com/nope"); !errors.Is(err, yt.ErrInvalidURL) {
		t.Fatalf("invalid URL error = %v, want yt.ErrInvalidURL", err)
	}
	select {
	case got := <-ch:
		t.Fatalf("error path published a snapshot: %+v", got)
	default:
	}
}

func TestSubscribeUnknownQueue(t *testing.T) {
	svc, _, _ := newTestService(t, oembedClient("x", ""))

	ch, unsubscribe := svc.Subscribe("nope")
	if ch != nil {
		t.Fatalf("unknown queue channel = %v, want nil", ch)
	}
	unsubscribe()
	unsubscribe()

	known, knownUnsubscribe := svc.Subscribe("sender")
	if known == nil {
		t.Fatal("known queue returned nil channel")
	}
	knownUnsubscribe()
}

func TestQueues(t *testing.T) {
	svc, st, _ := newTestService(t, oembedClient("unused", ""))
	ctx := context.Background()

	seed := func(queueID, videoID string) store.Item {
		t.Helper()
		item, duplicate, reactivated, err := st.Add(ctx, store.ItemInput{
			QueueID:      queueID,
			VideoID:      videoID,
			Title:        videoID,
			ThumbnailURL: "https://i.ytimg.com/vi/" + videoID + "/hqdefault.jpg",
		})
		if err != nil || duplicate || reactivated {
			t.Fatalf("seed %s: item %+v duplicate %v reactivated %v err %v", videoID, item, duplicate, reactivated, err)
		}
		return item
	}
	watched := seed("sender", "aaaaaaaaaaa")
	seed("sender", "bbbbbbbbbbb")
	seed("viewer", "ccccccccccc")
	if _, err := st.MarkWatched(ctx, "sender", watched.ID, "ended"); err != nil {
		t.Fatalf("MarkWatched: %v", err)
	}

	queues, err := svc.Queues(ctx)
	if err != nil {
		t.Fatalf("Queues: %v", err)
	}
	want := []QueueSummary{
		{ID: "sender", Label: "Sender", Pending: 1, Recent: 1},
		{ID: "viewer", Label: "Viewer", Pending: 1, Recent: 0},
	}
	if !reflect.DeepEqual(queues, want) {
		t.Fatalf("Queues = %+v, want %+v", queues, want)
	}
}

func TestSnapshotCountsBothQueues(t *testing.T) {
	svc, _, _ := newTestService(t, oembedClient("Counted", "Author"))
	ctx := context.Background()

	first, _, err := svc.Add(ctx, "sender", url1)
	if err != nil {
		t.Fatalf("Add first: %v", err)
	}
	if _, _, err := svc.Add(ctx, "sender", url2); err != nil {
		t.Fatalf("Add second: %v", err)
	}
	if _, _, err := svc.MarkWatched(ctx, "sender", first.Item.ID, "ended"); err != nil {
		t.Fatalf("MarkWatched: %v", err)
	}

	snap, err := svc.Snapshot(ctx, "viewer")
	if err != nil {
		t.Fatalf("Snapshot viewer: %v", err)
	}
	if snap.ID != "viewer" || snap.Label != "Viewer" {
		t.Fatalf("snapshot identity = (%q, %q), want (viewer, Viewer)", snap.ID, snap.Label)
	}
	wantQueues := []QueueSummary{
		{ID: "sender", Label: "Sender", Pending: 1, Recent: 1},
		{ID: "viewer", Label: "Viewer"},
	}
	if !reflect.DeepEqual(snap.Queues, wantQueues) {
		t.Fatalf("queues = %+v, want %+v", snap.Queues, wantQueues)
	}
	if len(snap.Items) != 0 || len(snap.Recent) != 0 {
		t.Fatalf("viewer items = %+v recent = %+v, want empty", snap.Items, snap.Recent)
	}
	if snap.Items == nil || snap.Recent == nil {
		t.Fatal("snapshot slices must be non-nil")
	}
}

func TestPing(t *testing.T) {
	st, err := store.OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	svc := NewService(st, NewBroker(), []config.Queue{{ID: "sender", Label: "Sender"}}, 20, nil)
	if err := svc.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := svc.Ping(context.Background()); err == nil {
		t.Fatal("Ping succeeded after the store was closed")
	}
}
