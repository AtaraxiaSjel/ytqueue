package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ataraxia/ytqueue/internal/service"
)

const (
	sseAddID       = "ssemutate01"
	sseCancelID    = "ssecancel01"
	sseHeartbeatID = "sseheartb01"
)

func newSSEServer(t *testing.T, shutdown context.Context) (*service.Service, *httptest.Server) {
	t.Helper()
	svc, mux := newTestMux(t, nil)
	New(svc).RegisterEvents(mux, shutdown)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return svc, srv
}

// sseStream wraps a live SSE response with a bounded frame reader. The reader
// goroutine is tied to the request context so a failure cannot wedge the
// suite.
type sseStream struct {
	resp   *http.Response
	cancel context.CancelFunc
	frames <-chan string
	done   <-chan struct{}
}

func openSSEStream(t *testing.T, srv *httptest.Server, path string) *sseStream {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
	if err != nil {
		cancel()
		t.Fatalf("build SSE request: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		cancel()
		t.Fatalf("open SSE stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("SSE status = %d, want 200 (body %q)", resp.StatusCode, body)
	}

	frames := make(chan string)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(frames)
		scanner := bufio.NewScanner(resp.Body)
		var lines []string
		for scanner.Scan() {
			line := scanner.Text()
			if line != "" {
				lines = append(lines, line)
				continue
			}
			if len(lines) == 0 {
				continue
			}
			frame := strings.Join(lines, "\n")
			lines = lines[:0]
			select {
			case frames <- frame:
			case <-ctx.Done():
				return
			}
		}
	}()

	t.Cleanup(func() {
		cancel()
		_ = resp.Body.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Errorf("SSE reader did not stop after cancel")
		}
	})

	return &sseStream{resp: resp, cancel: cancel, frames: frames, done: done}
}

func (s *sseStream) nextFrame(t *testing.T) string {
	t.Helper()
	select {
	case frame, ok := <-s.frames:
		if !ok {
			t.Fatal("SSE stream ended before the expected frame")
		}
		return frame
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an SSE frame")
		return ""
	}
}

// expectEnded consumes frames until the stream closes, failing if it does not
// end within the deadline.
func (s *sseStream) expectEnded(t *testing.T) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-s.frames:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("SSE stream did not end within 2s")
		}
	}
}

func parseSSEFrame(frame string) (event, data string) {
	for _, line := range strings.Split(frame, "\n") {
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		}
	}
	return event, data
}

func readInitialFrames(t *testing.T, stream *sseStream) {
	t.Helper()
	if first := stream.nextFrame(t); first != "retry: 3000" {
		t.Fatalf("first frame = %q, want retry: 3000", first)
	}
	second := stream.nextFrame(t)
	event, data := parseSSEFrame(second)
	if event != "snapshot" || data == "" {
		t.Fatalf("second frame = %q, want a snapshot event", second)
	}
}

func decodeSSEData[T any](t *testing.T, data string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(data), &v); err != nil {
		t.Fatalf("decode SSE data %q: %v", data, err)
	}
	return v
}

func snapshotHasVideo(snap snapshotResponse, videoID string) bool {
	for _, item := range snap.Items {
		if item.VideoID == videoID {
			return true
		}
	}
	return false
}

func TestSSEInitialSnapshot(t *testing.T) {
	_, srv := newSSEServer(t, context.Background())

	stream := openSSEStream(t, srv, "/api/queues/sender/events")
	for header, want := range map[string]string{
		"Content-Type":      "text/event-stream",
		"Cache-Control":     "no-cache, no-transform",
		"X-Accel-Buffering": "no",
	} {
		if got := stream.resp.Header.Get(header); got != want {
			t.Fatalf("%s = %q, want %q", header, got, want)
		}
	}

	if first := stream.nextFrame(t); first != "retry: 3000" {
		t.Fatalf("first frame = %q, want retry: 3000", first)
	}
	event, data := parseSSEFrame(stream.nextFrame(t))
	if event != "snapshot" || data == "" {
		t.Fatalf("snapshot frame = (event %q, data %q), want snapshot event", event, data)
	}

	resp, err := srv.Client().Get(srv.URL + "/api/queues/sender")
	if err != nil {
		t.Fatalf("GET snapshot: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET snapshot body: %v", err)
	}
	// writeJSON terminates with a newline the SSE data line cannot carry.
	want := strings.TrimSuffix(string(body), "\n")
	if data != want {
		t.Fatalf("stream data = %q, want GET body %q", data, want)
	}
}

func TestSSEPostMutationSnapshot(t *testing.T) {
	svc, srv := newSSEServer(t, context.Background())

	stream := openSSEStream(t, srv, "/api/queues/sender/events")
	readInitialFrames(t, stream)

	if _, _, err := svc.Add(context.Background(), "sender", videoURL(sseAddID)); err != nil {
		t.Fatalf("Add: %v", err)
	}

	frame := stream.nextFrame(t)
	event, data := parseSSEFrame(frame)
	if event != "snapshot" || data == "" {
		t.Fatalf("mutation frame = %q, want a snapshot event", frame)
	}
	snap := decodeSSEData[snapshotResponse](t, data)
	if !snapshotHasVideo(snap, sseAddID) {
		t.Fatalf("snapshot items lack %s: %+v", sseAddID, snap.Items)
	}
}

func TestSSEUnknownQueue(t *testing.T) {
	_, srv := newSSEServer(t, context.Background())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/queues/nope/events", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("GET events: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want JSON", got)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var errResp errorResponse
	if err := json.Unmarshal(body, &errResp); err != nil {
		t.Fatalf("404 body is not JSON: %v (body %q)", err, body)
	}
	if errResp.Error.Code != "queue_not_found" {
		t.Fatalf("error code = %q, want queue_not_found", errResp.Error.Code)
	}
	for _, marker := range []string{"retry:", "event:", "data:", ": ping"} {
		if strings.Contains(string(body), marker) {
			t.Fatalf("404 body contains stream bytes %q: %q", marker, body)
		}
	}
}

func TestSSEClientCancel(t *testing.T) {
	svc, srv := newSSEServer(t, context.Background())

	stream := openSSEStream(t, srv, "/api/queues/sender/events")
	readInitialFrames(t, stream)

	stream.cancel()
	stream.expectEnded(t)

	// A fresh subscriber must still see mutations after the canceled stream
	// unsubscribed; the broadcast must also return without blocking.
	ch, unsubscribe := svc.Subscribe("sender")
	defer unsubscribe()
	if _, _, err := svc.Add(context.Background(), "sender", videoURL(sseCancelID)); err != nil {
		t.Fatalf("Add after cancel: %v", err)
	}
	select {
	case snap := <-ch:
		if !snapshotHasVideo(snapshotToDTO(snap), sseCancelID) {
			t.Fatalf("fresh subscriber snapshot lacks %s: %+v", sseCancelID, snap.Items)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fresh subscriber did not receive the mutation")
	}
}

func TestSSEShutdown(t *testing.T) {
	shutdown, cancelShutdown := context.WithCancel(context.Background())
	t.Cleanup(cancelShutdown)

	_, srv := newSSEServer(t, shutdown)
	stream := openSSEStream(t, srv, "/api/queues/sender/events")
	readInitialFrames(t, stream)

	cancelShutdown()
	stream.expectEnded(t)
}

func TestSSEHeartbeatFraming(t *testing.T) {
	prev := heartbeatInterval
	heartbeatInterval = 20 * time.Millisecond
	t.Cleanup(func() { heartbeatInterval = prev })

	svc, srv := newSSEServer(t, context.Background())
	stream := openSSEStream(t, srv, "/api/queues/sender/events")
	readInitialFrames(t, stream)

	awaitPing := func() {
		t.Helper()
		for {
			frame := stream.nextFrame(t)
			event, data := parseSSEFrame(frame)
			switch {
			case frame == ": ping":
				return
			case event == "snapshot" && data != "":
				decodeSSEData[snapshotResponse](t, data)
			default:
				t.Fatalf("unexpected frame %q", frame)
			}
		}
	}
	awaitPing()

	if _, _, err := svc.Add(context.Background(), "sender", videoURL(sseHeartbeatID)); err != nil {
		t.Fatalf("Add: %v", err)
	}

	found := false
	for !found {
		frame := stream.nextFrame(t)
		event, data := parseSSEFrame(frame)
		switch {
		case frame == ": ping":
		case event == "snapshot" && data != "":
			found = snapshotHasVideo(decodeSSEData[snapshotResponse](t, data), sseHeartbeatID)
		default:
			t.Fatalf("unexpected frame %q", frame)
		}
	}

	// Framing must survive the interleaved pings and snapshot.
	awaitPing()
}
