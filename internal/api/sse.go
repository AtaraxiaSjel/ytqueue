package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/ataraxia/ytqueue/internal/service"
)

// heartbeatInterval is a var so tests can shorten it.
var heartbeatInterval = 25 * time.Second

// RegisterEvents adds the per-queue snapshot stream.
func (h *Handler) RegisterEvents(mux *http.ServeMux, shutdown context.Context) {
	mux.HandleFunc("GET /api/queues/{queue}/events", h.events(shutdown))
	mux.HandleFunc("/api/queues/{queue}/events", h.methodNotAllowed)
}

func (h *Handler) events(shutdown context.Context) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		queue := r.PathValue("queue")

		// Resolve the queue before writing stream headers so an unknown queue
		// still gets the normal JSON 404.
		snap, err := h.svc.Snapshot(r.Context(), queue)
		if err != nil {
			writeError(w, err)
			return
		}

		// Subscribe before the initial frame: a mutation landing between the
		// snapshot read and here is buffered in the cap-1 channel and arrives
		// right after it, so no state change is lost.
		ch, unsubscribe := h.svc.Subscribe(queue)
		defer unsubscribe()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)

		// A server-wide WriteTimeout would cut long-lived streams short; clear
		// it so only client disconnects or shutdown end this response.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

		if err := writeFrame(w, []byte("retry: 3000\n\n")); err != nil {
			return
		}
		frame, err := snapshotFrame(snap)
		if err != nil {
			return
		}
		if err := writeFrame(w, frame); err != nil {
			return
		}

		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-shutdown.Done():
				return
			case <-ticker.C:
				if err := writeFrame(w, []byte(": ping\n\n")); err != nil {
					return
				}
			case next, ok := <-ch:
				if !ok {
					return
				}
				frame, err := snapshotFrame(next)
				if err != nil {
					return
				}
				if err := writeFrame(w, frame); err != nil {
					return
				}
			}
		}
	}
}

func snapshotFrame(snap service.Snapshot) ([]byte, error) {
	data, err := json.Marshal(snapshotToDTO(snap))
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 0, len(data)+len("event: snapshot\ndata: \n\n"))
	frame = append(frame, "event: snapshot\ndata: "...)
	frame = append(frame, data...)
	frame = append(frame, "\n\n"...)
	return frame, nil
}

func writeFrame(w http.ResponseWriter, frame []byte) error {
	if _, err := w.Write(frame); err != nil {
		return err
	}
	// Without a Flusher the write above is the best we can do.
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}
