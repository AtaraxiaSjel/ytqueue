package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ataraxia/ytqueue/internal/config"
	"github.com/ataraxia/ytqueue/internal/service"
	"github.com/ataraxia/ytqueue/internal/store"
)

const (
	id1 = "dQw4w9WgXcQ"
	id2 = "abcdefghijk"
	id3 = "zyxwvutsrqp"

	testTitle  = "Test Video"
	testAuthor = "Test Author"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func stubClient() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		videoID := id1
		if raw := r.URL.Query().Get("url"); raw != "" {
			if u, err := url.Parse(raw); err == nil {
				if v := u.Query().Get("v"); v != "" {
					videoID = v
				}
			}
		}
		body := fmt.Sprintf(`{"title":%q,"author_name":%q,"thumbnail_url":%q}`,
			testTitle, testAuthor, "https://i.ytimg.com/vi/"+videoID+"/hqdefault.jpg")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})}
}

func failingClient() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network unavailable")
	})}
}

func newTestMux(t *testing.T, client *http.Client) (*service.Service, *http.ServeMux) {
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
	if client == nil {
		client = stubClient()
	}
	queues := []config.Queue{{ID: "sender", Label: "Sender"}, {ID: "viewer", Label: "Viewer"}}
	svc := service.NewService(st, service.NewBroker(), queues, 20, client)
	mux := &http.ServeMux{}
	New(svc).Register(mux)
	return svc, mux
}

func do(t *testing.T, mux *http.ServeMux, method, path, body, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	return rec
}

func doJSON(t *testing.T, mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, mux, method, path, body, "application/json")
}

func decodeResponse[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return v
}

func assertError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, status, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want JSON", got)
	}
	body := decodeResponse[errorResponse](t, rec)
	if body.Error.Code != code {
		t.Fatalf("error code = %q, want %q", body.Error.Code, code)
	}
	if body.Error.Message == "" {
		t.Fatal("error message is empty")
	}
}

func videoURL(videoID string) string {
	return "https://www.youtube.com/watch?v=" + videoID
}

func addItem(t *testing.T, mux *http.ServeMux, queue, videoID string) itemDTO {
	t.Helper()
	rec := doJSON(t, mux, http.MethodPost, "/api/queues/"+queue+"/items", `{"url":"`+videoURL(videoID)+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add %s to %s: status = %d, want 201 (body %q)", videoID, queue, rec.Code, rec.Body.String())
	}
	return decodeResponse[addResponse](t, rec).Item
}

func snapshotOf(t *testing.T, mux *http.ServeMux, queue string) snapshotResponse {
	t.Helper()
	rec := do(t, mux, http.MethodGet, "/api/queues/"+queue, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("snapshot %s: status = %d, want 200 (body %q)", queue, rec.Code, rec.Body.String())
	}
	return decodeResponse[snapshotResponse](t, rec)
}

func assertNoInternalItemKeys(t *testing.T, item map[string]any) {
	t.Helper()
	for _, key := range []string{"position", "state", "queueId"} {
		if _, ok := item[key]; ok {
			t.Fatalf("item JSON contains internal key %q: %v", key, item)
		}
	}
}

func TestListQueues(t *testing.T) {
	_, mux := newTestMux(t, nil)

	rec := do(t, mux, http.MethodGet, "/api/queues", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want JSON", got)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw body: %v", err)
	}
	if len(raw) != 1 {
		t.Fatalf("top-level keys = %v, want only queues", raw)
	}
	if _, ok := raw["queues"]; !ok {
		t.Fatalf("top-level keys = %v, want queues", raw)
	}

	got := decodeResponse[queuesResponse](t, rec).Queues
	want := []queueDTO{
		{ID: "sender", Label: "Sender"},
		{ID: "viewer", Label: "Viewer"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("queues = %+v, want %+v", got, want)
	}
}

func TestGetSnapshot(t *testing.T) {
	_, mux := newTestMux(t, nil)

	a := addItem(t, mux, "sender", id1)
	b := addItem(t, mux, "sender", id2)
	c := addItem(t, mux, "sender", id3)

	rec := doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/watched", a.ID), `{"reason":"skipped"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("mark watched: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/defer", b.ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("defer: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	snap := snapshotOf(t, mux, "sender")
	if snap.ID != "sender" || snap.Label != "Sender" {
		t.Fatalf("snapshot identity = (%q, %q), want (sender, Sender)", snap.ID, snap.Label)
	}
	wantQueues := []queueDTO{
		{ID: "sender", Label: "Sender", Pending: 2, Recent: 1},
		{ID: "viewer", Label: "Viewer"},
	}
	if !reflect.DeepEqual(snap.Queues, wantQueues) {
		t.Fatalf("queues = %+v, want %+v", snap.Queues, wantQueues)
	}
	if len(snap.Items) != 2 || snap.Items[0].ID != c.ID || snap.Items[1].ID != b.ID {
		t.Fatalf("items = %+v, want ordered [%d %d]", snap.Items, c.ID, b.ID)
	}
	if len(snap.Recent) != 1 || snap.Recent[0].ID != a.ID {
		t.Fatalf("recent = %+v, want [%d]", snap.Recent, a.ID)
	}
	for _, item := range snap.Items {
		if _, err := time.Parse(time.RFC3339, item.AddedAt); err != nil {
			t.Fatalf("pending addedAt %q: %v", item.AddedAt, err)
		}
		if item.WatchedAt != "" || item.WatchedReason != "" {
			t.Fatalf("pending item has watched fields: %+v", item)
		}
	}
	recent := snap.Recent[0]
	if _, err := time.Parse(time.RFC3339, recent.WatchedAt); err != nil {
		t.Fatalf("recent watchedAt %q: %v", recent.WatchedAt, err)
	}
	if recent.WatchedReason != "skipped" {
		t.Fatalf("recent reason = %q, want skipped", recent.WatchedReason)
	}
	if recent.AddedAt != "" {
		t.Fatalf("recent addedAt = %q, want empty", recent.AddedAt)
	}

	rec = do(t, mux, http.MethodGet, "/api/queues/sender", "", "")
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw body: %v", err)
	}
	var rawItems, rawRecent []map[string]any
	if err := json.Unmarshal(raw["items"], &rawItems); err != nil {
		t.Fatalf("decode raw items: %v", err)
	}
	if err := json.Unmarshal(raw["recent"], &rawRecent); err != nil {
		t.Fatalf("decode raw recent: %v", err)
	}
	for _, item := range rawItems {
		assertNoInternalItemKeys(t, item)
		if _, ok := item["addedAt"]; !ok {
			t.Fatalf("pending item lacks addedAt: %v", item)
		}
		if _, ok := item["watchedAt"]; ok {
			t.Fatalf("pending item has watchedAt: %v", item)
		}
		if _, ok := item["watchedReason"]; ok {
			t.Fatalf("pending item has watchedReason: %v", item)
		}
	}
	for _, item := range rawRecent {
		assertNoInternalItemKeys(t, item)
		if _, ok := item["addedAt"]; ok {
			t.Fatalf("recent item has addedAt: %v", item)
		}
		if _, ok := item["watchedAt"]; !ok {
			t.Fatalf("recent item lacks watchedAt: %v", item)
		}
		if _, ok := item["watchedReason"]; !ok {
			t.Fatalf("recent item lacks watchedReason: %v", item)
		}
	}

	rec = do(t, mux, http.MethodGet, "/api/queues/nope", "", "")
	assertError(t, rec, http.StatusNotFound, "queue_not_found")
}

func TestAdd(t *testing.T) {
	_, mux := newTestMux(t, nil)
	target := "/api/queues/sender/items"
	rawURL := videoURL(id1) + "&t=90"

	rec := doJSON(t, mux, http.MethodPost, target, `{"url":"`+rawURL+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add: status = %d, want 201 (body %q)", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw body: %v", err)
	}
	if got := string(raw["warning"]); got != "null" {
		t.Fatalf("warning = %s, want null", got)
	}

	first := decodeResponse[addResponse](t, rec)
	if first.Duplicate || first.Reactivated {
		t.Fatalf("add flags = duplicate %v, reactivated %v; want both false", first.Duplicate, first.Reactivated)
	}
	if first.Warning != nil {
		t.Fatalf("warning = %q, want nil", *first.Warning)
	}
	item := first.Item
	if item.VideoID != id1 || item.Title != testTitle || item.Author != testAuthor {
		t.Fatalf("item = %+v, want stub metadata", item)
	}
	if item.Thumbnail != "https://i.ytimg.com/vi/"+id1+"/hqdefault.jpg" {
		t.Fatalf("thumbnail = %q", item.Thumbnail)
	}
	if item.IsShort {
		t.Fatal("isShort = true, want false")
	}
	if item.StartSeconds != 90 {
		t.Fatalf("startSeconds = %d, want 90", item.StartSeconds)
	}
	if _, err := time.Parse(time.RFC3339, item.AddedAt); err != nil {
		t.Fatalf("addedAt %q: %v", item.AddedAt, err)
	}

	rec = doJSON(t, mux, http.MethodPost, target, `{"url":"`+rawURL+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("duplicate add: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	dup := decodeResponse[addResponse](t, rec)
	if !dup.Duplicate || dup.Reactivated || dup.Item.ID != item.ID {
		t.Fatalf("duplicate response = %+v, want duplicate of %d", dup, item.ID)
	}

	rec = doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/watched", item.ID), `{"reason":"ended"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("mark watched: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodPost, target, `{"url":"`+rawURL+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reactivating add: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	reactivated := decodeResponse[addResponse](t, rec)
	if reactivated.Duplicate || !reactivated.Reactivated || reactivated.Item.ID != item.ID {
		t.Fatalf("reactivation response = %+v, want reactivated %d", reactivated, item.ID)
	}
	if reactivated.Item.WatchedAt != "" || reactivated.Item.WatchedReason != "" {
		t.Fatalf("reactivated item has watched fields: %+v", reactivated.Item)
	}
	if _, err := time.Parse(time.RFC3339, reactivated.Item.AddedAt); err != nil {
		t.Fatalf("reactivated addedAt %q: %v", reactivated.Item.AddedAt, err)
	}

	rec = doJSON(t, mux, http.MethodPost, target, `{"url":"https://example.com/nope"}`)
	assertError(t, rec, http.StatusUnprocessableEntity, "invalid_url")

	rec = doJSON(t, mux, http.MethodPost, "/api/queues/nope/items", `{"url":"`+videoURL(id2)+`"}`)
	assertError(t, rec, http.StatusNotFound, "queue_not_found")

	_, failMux := newTestMux(t, failingClient())
	rec = doJSON(t, failMux, http.MethodPost, target, `{"url":"`+videoURL(id2)+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("fallback add: status = %d, want 201 (body %q)", rec.Code, rec.Body.String())
	}
	failed := decodeResponse[addResponse](t, rec)
	if failed.Warning == nil || *failed.Warning != "metadata_unavailable" {
		t.Fatalf("warning = %v, want metadata_unavailable", failed.Warning)
	}
	if failed.Item.Title != "YouTube "+id2 || failed.Item.Author != "" {
		t.Fatalf("fallback item = %+v, want fallback metadata", failed.Item)
	}
}

func TestWatched(t *testing.T) {
	_, mux := newTestMux(t, nil)
	added := addItem(t, mux, "sender", id1)
	watchedPath := fmt.Sprintf("/api/queues/sender/items/%d/watched", added.ID)

	rec := doJSON(t, mux, http.MethodPost, watchedPath, `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("mark watched: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	first := decodeResponse[itemResponse](t, rec).Item
	if first.WatchedReason != "ended" {
		t.Fatalf("reason = %q, want ended default", first.WatchedReason)
	}
	if first.WatchedAt == "" {
		t.Fatal("watchedAt is empty")
	}
	if _, err := time.Parse(time.RFC3339, first.WatchedAt); err != nil {
		t.Fatalf("watchedAt %q: %v", first.WatchedAt, err)
	}
	if first.AddedAt != "" {
		t.Fatalf("watched item addedAt = %q, want empty", first.AddedAt)
	}

	rec = doJSON(t, mux, http.MethodPost, watchedPath, `{"reason":"skipped"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-mark watched: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	again := decodeResponse[itemResponse](t, rec).Item
	if again.WatchedReason != "ended" || again.WatchedAt != first.WatchedAt {
		t.Fatalf("re-mark = %+v, want unchanged reason/time", again)
	}

	other := addItem(t, mux, "sender", id2)
	rec = doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/watched", other.ID), `{"reason":"loud"}`)
	assertError(t, rec, http.StatusUnprocessableEntity, "invalid_reason")

	rec = doJSON(t, mux, http.MethodPost, "/api/queues/sender/items/999999/watched", `{"reason":"ended"}`)
	assertError(t, rec, http.StatusNotFound, "item_not_found")
}

func TestReturnDefer(t *testing.T) {
	_, mux := newTestMux(t, nil)

	a := addItem(t, mux, "sender", id1)
	b := addItem(t, mux, "sender", id2)
	c := addItem(t, mux, "sender", id3)

	rec := doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/defer", a.ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("defer head: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if deferred := decodeResponse[itemResponse](t, rec).Item; deferred.ID != a.ID {
		t.Fatalf("deferred item = %+v, want %d", deferred, a.ID)
	}
	snap := snapshotOf(t, mux, "sender")
	if len(snap.Items) != 3 || snap.Items[0].ID != b.ID || snap.Items[1].ID != c.ID || snap.Items[2].ID != a.ID {
		t.Fatalf("order after defer = %+v, want [%d %d %d]", snap.Items, b.ID, c.ID, a.ID)
	}

	rec = doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/watched", b.ID), `{"reason":"ended"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("mark watched: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/defer", b.ID), "")
	assertError(t, rec, http.StatusConflict, "not_pending")

	rec = doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/return", c.ID), "")
	assertError(t, rec, http.StatusConflict, "not_watched")

	rec = doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/return", b.ID), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("return watched: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	returned := decodeResponse[itemResponse](t, rec).Item
	if returned.ID != b.ID {
		t.Fatalf("returned item = %+v, want %d", returned, b.ID)
	}
	if returned.AddedAt == "" || returned.WatchedAt != "" || returned.WatchedReason != "" {
		t.Fatalf("returned item fields = %+v, want pending timestamps", returned)
	}
	snap = snapshotOf(t, mux, "sender")
	if len(snap.Items) != 3 || snap.Items[0].ID != b.ID || snap.Items[1].ID != c.ID || snap.Items[2].ID != a.ID {
		t.Fatalf("order after return = %+v, want [%d %d %d]", snap.Items, b.ID, c.ID, a.ID)
	}
}

func TestDeleteRecent(t *testing.T) {
	_, mux := newTestMux(t, nil)

	pending := addItem(t, mux, "sender", id1)
	watched := addItem(t, mux, "sender", id2)
	rec := doJSON(t, mux, http.MethodPost, fmt.Sprintf("/api/queues/sender/items/%d/watched", watched.ID), `{"reason":"ended"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("mark watched: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	rec = do(t, mux, http.MethodDelete, fmt.Sprintf("/api/queues/sender/recent/%d", watched.ID), "", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete recent: status = %d, want 204 (body %q)", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("delete recent body = %q, want empty", rec.Body.String())
	}
	if len(snapshotOf(t, mux, "sender").Recent) != 0 {
		t.Fatal("recent is not empty after delete")
	}

	rec = do(t, mux, http.MethodDelete, fmt.Sprintf("/api/queues/sender/recent/%d", pending.ID), "", "")
	assertError(t, rec, http.StatusConflict, "not_watched")

	rec = do(t, mux, http.MethodDelete, "/api/queues/sender/recent/999999", "", "")
	assertError(t, rec, http.StatusNotFound, "item_not_found")

	rec = do(t, mux, http.MethodDelete, "/api/queues/sender/recent/not-a-number", "", "")
	assertError(t, rec, http.StatusNotFound, "item_not_found")
}

func TestRequestGates(t *testing.T) {
	_, mux := newTestMux(t, nil)
	target := "/api/queues/sender/items"
	valid := `{"url":"` + videoURL(id1) + `"}`

	rec := do(t, mux, http.MethodPost, target, valid, "")
	assertError(t, rec, http.StatusUnsupportedMediaType, "unsupported_media_type")

	rec = do(t, mux, http.MethodPost, target, valid, "text/plain")
	assertError(t, rec, http.StatusUnsupportedMediaType, "unsupported_media_type")

	rec = do(t, mux, http.MethodPost, target, "{", "application/json")
	assertError(t, rec, http.StatusBadRequest, "invalid_json")

	rec = do(t, mux, http.MethodPost, target, `{"url":"`+videoURL(id1)+`","x":1}`, "application/json")
	assertError(t, rec, http.StatusBadRequest, "invalid_json")

	rec = do(t, mux, http.MethodPost, target, "", "application/json")
	assertError(t, rec, http.StatusBadRequest, "invalid_json")

	rec = do(t, mux, http.MethodPost, target, `{"url":"`+strings.Repeat("a", 65<<10)+`"}`, "application/json")
	assertError(t, rec, http.StatusRequestEntityTooLarge, "payload_too_large")

	rec = do(t, mux, http.MethodPost, target, valid, "application/json; charset=utf-8")
	if rec.Code != http.StatusCreated {
		t.Fatalf("charset request: status = %d, want 201 (body %q)", rec.Code, rec.Body.String())
	}

	rec = do(t, mux, http.MethodGet, "/api/queues/sender/items", "", "")
	assertError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
}
