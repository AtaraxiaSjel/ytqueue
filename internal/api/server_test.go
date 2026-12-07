package api

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/ataraxia/ytqueue/internal/config"
	"github.com/ataraxia/ytqueue/internal/service"
	"github.com/ataraxia/ytqueue/internal/store"
	"github.com/ataraxia/ytqueue/web"
)

func newTestHandlerServer(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.OpenStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	t.Cleanup(func() {
		// TestHealthz closes the store itself; a second close is expected.
		_ = st.Close()
	})
	cfg := config.Config{
		Queues:   []config.Queue{{ID: "sender", Label: "Sender"}, {ID: "viewer", Label: "Viewer"}},
		ExtToken: "tok",
	}
	svc := service.NewService(st, service.NewBroker(), cfg.Queues, 20, stubClient())
	srv := httptest.NewServer(NewHandler(cfg, svc, web.Static, context.Background()))
	t.Cleanup(srv.Close)
	return srv, st
}

func getWithHeaders(t *testing.T, client *http.Client, url string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request %s: %v", url, err)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body of %s: %v", url, err)
	}
	return resp, string(body)
}

func TestHealthz(t *testing.T) {
	srv, st := newTestHandlerServer(t)

	resp, body := getWithHeaders(t, http.DefaultClient, srv.URL+"/healthz", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", resp.StatusCode, body)
	}
	if body != "ok" {
		t.Fatalf("body = %q, want ok", body)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/plain", got)
	}

	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	resp, body = getWithHeaders(t, http.DefaultClient, srv.URL+"/healthz", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status after store close = %d, want 503 (body %q)", resp.StatusCode, body)
	}
}

func TestQueuePage(t *testing.T) {
	srv, _ := newTestHandlerServer(t)

	want, err := fs.ReadFile(web.Static, "static/index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}

	resp, body := getWithHeaders(t, http.DefaultClient, srv.URL+"/q/sender", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", resp.StatusCode, body)
	}
	if body != string(want) {
		t.Fatalf("body = %q, want embedded index.html", body)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/html; charset=utf-8", got)
	}
	if got := resp.Header.Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Fatalf("Referrer-Policy = %q, want strict-origin-when-cross-origin", got)
	}

	resp, body = getWithHeaders(t, http.DefaultClient, srv.URL+"/q/nope", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown queue status = %d, want 404 (body %q)", resp.StatusCode, body)
	}
}

func TestRootRedirect(t *testing.T) {
	srv, _ := newTestHandlerServer(t)
	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	resp, body := getWithHeaders(t, noRedirect, srv.URL+"/", nil)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want 302 (body %q)", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Location"); got != "/q/sender" {
		t.Fatalf("Location = %q, want /q/sender", got)
	}
}

func TestStaticServed(t *testing.T) {
	srv, _ := newTestHandlerServer(t)

	want, err := fs.ReadFile(web.Static, "static/index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}

	resp, body := getWithHeaders(t, http.DefaultClient, srv.URL+"/static/index.html", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", resp.StatusCode, body)
	}
	if body != string(want) {
		t.Fatalf("body = %q, want embedded index.html", body)
	}
}

func TestExtTokenWired(t *testing.T) {
	srv, _ := newTestHandlerServer(t)

	resp, body := getWithHeaders(t, http.DefaultClient, srv.URL+"/api/ext/queues", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status without token = %d, want 401 (body %q)", resp.StatusCode, body)
	}

	resp, body = getWithHeaders(t, http.DefaultClient, srv.URL+"/api/ext/queues",
		map[string]string{"X-Ext-Token": "tok"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status with token = %d, want 200 (body %q)", resp.StatusCode, body)
	}
}

func TestUnknownPath(t *testing.T) {
	srv, _ := newTestHandlerServer(t)

	resp, body := getWithHeaders(t, http.DefaultClient, srv.URL+"/definitely/not/a/route", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %q)", resp.StatusCode, body)
	}
}
