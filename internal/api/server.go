package api

import (
	"context"
	"io/fs"
	"net/http"
	"time"

	"github.com/ataraxia/ytqueue/internal/config"
	"github.com/ataraxia/ytqueue/internal/service"
)

// NewHandler composes the JSON API, the extension API, the SSE stream, health
// checks, and the embedded web shell into one handler.
func NewHandler(cfg config.Config, svc *service.Service, assets fs.FS, shutdown context.Context) http.Handler {
	mux := http.NewServeMux()
	h := New(svc)
	h.Register(mux)
	h.RegisterExt(mux, cfg.ExtToken)
	h.RegisterEvents(mux, shutdown)

	// Healthz stays outside the JSON /api contract: probes only need a status.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := svc.Ping(ctx); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	staticFS, err := fs.Sub(assets, "static")
	var index []byte
	if err == nil {
		index, err = fs.ReadFile(staticFS, "index.html")
	}
	if err != nil {
		// The embed guarantees the file, but a broken assets FS must surface
		// as an error response rather than a panic at startup.
		unavailable := func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "web assets unavailable", http.StatusInternalServerError)
		}
		mux.HandleFunc("GET /q/{queue}", unavailable)
		mux.HandleFunc("GET /{$}", unavailable)
		mux.HandleFunc("GET /static/", unavailable)
		return mux
	}

	// One shell serves every queue: the JS reads the queue ID from the path.
	mux.HandleFunc("GET /q/{queue}", func(w http.ResponseWriter, r *http.Request) {
		if !queueConfigured(cfg, r.PathValue("queue")) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(index)
	})

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		// 302 rather than 301/308: a permanent redirect would be cached even
		// after the first configured queue changes.
		http.Redirect(w, r, "/q/"+cfg.Queues[0].ID, http.StatusFound)
	})

	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(staticFS)))
	return mux
}

func queueConfigured(cfg config.Config, queue string) bool {
	for _, q := range cfg.Queues {
		if q.ID == queue {
			return true
		}
	}
	return false
}
