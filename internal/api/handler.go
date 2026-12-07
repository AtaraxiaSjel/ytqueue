// Package api exposes the HTTP JSON contract on top of the service layer.
package api

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"

	"github.com/ataraxia/ytqueue/internal/service"
	"github.com/ataraxia/ytqueue/internal/store"
)

const maxBodyBytes = 64 << 10

type Handler struct {
	svc *service.Service
}

func New(svc *service.Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) Register(mux *http.ServeMux) {
	// ServeMux answers a method mismatch with a plain-text 405. The bare path
	// registered alongside each method pattern sends those requests through
	// our JSON writer; the method pattern is more specific and still wins for
	// its own method.
	mux.HandleFunc("GET /api/queues", h.listQueues)
	mux.HandleFunc("/api/queues", h.methodNotAllowed)

	mux.HandleFunc("GET /api/queues/{queue}", h.getSnapshot)
	mux.HandleFunc("/api/queues/{queue}", h.methodNotAllowed)

	mux.HandleFunc("POST /api/queues/{queue}/items", h.addItem)
	mux.HandleFunc("/api/queues/{queue}/items", h.methodNotAllowed)

	mux.HandleFunc("POST /api/queues/{queue}/items/{id}/watched", h.markWatched)
	mux.HandleFunc("/api/queues/{queue}/items/{id}/watched", h.methodNotAllowed)

	mux.HandleFunc("POST /api/queues/{queue}/items/{id}/return", h.returnItem)
	mux.HandleFunc("/api/queues/{queue}/items/{id}/return", h.methodNotAllowed)

	mux.HandleFunc("POST /api/queues/{queue}/items/{id}/defer", h.deferItem)
	mux.HandleFunc("/api/queues/{queue}/items/{id}/defer", h.methodNotAllowed)

	mux.HandleFunc("DELETE /api/queues/{queue}/recent/{id}", h.deleteRecent)
	mux.HandleFunc("/api/queues/{queue}/recent/{id}", h.methodNotAllowed)
}

func (h *Handler) listQueues(w http.ResponseWriter, r *http.Request) {
	queues, err := h.svc.Queues(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, queuesResponse{Queues: queuesToDTO(queues)})
}

func (h *Handler) getSnapshot(w http.ResponseWriter, r *http.Request) {
	snap, err := h.svc.Snapshot(r.Context(), r.PathValue("queue"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snapshotToDTO(snap))
}

func (h *Handler) addItem(w http.ResponseWriter, r *http.Request) {
	var req addRequest
	if apiErr := decodeJSON(w, r, &req); apiErr != nil {
		apiErr.write(w)
		return
	}

	res, _, err := h.svc.Add(r.Context(), r.PathValue("queue"), req.URL)
	if err != nil {
		writeError(w, err)
		return
	}

	status := http.StatusCreated
	if res.Duplicate || res.Reactivated {
		status = http.StatusOK
	}
	resp := addResponse{
		Item:        itemToDTO(res.Item),
		Duplicate:   res.Duplicate,
		Reactivated: res.Reactivated,
	}
	if res.Warning != "" {
		warning := res.Warning
		resp.Warning = &warning
	}
	writeJSON(w, status, resp)
}

func (h *Handler) markWatched(w http.ResponseWriter, r *http.Request) {
	var req watchedRequest
	if apiErr := decodeJSON(w, r, &req); apiErr != nil {
		apiErr.write(w)
		return
	}
	// The store rejects an empty reason, so the default has to land before
	// the call rather than after it.
	reason := req.Reason
	if reason == "" {
		reason = "ended"
	}

	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	item, _, err := h.svc.MarkWatched(r.Context(), r.PathValue("queue"), id, reason)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, itemResponse{Item: itemToDTO(item)})
}

func (h *Handler) returnItem(w http.ResponseWriter, r *http.Request) {
	if apiErr := requireJSONContentType(r); apiErr != nil {
		apiErr.write(w)
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	item, _, err := h.svc.Return(r.Context(), r.PathValue("queue"), id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, itemResponse{Item: itemToDTO(item)})
}

func (h *Handler) deferItem(w http.ResponseWriter, r *http.Request) {
	if apiErr := requireJSONContentType(r); apiErr != nil {
		apiErr.write(w)
		return
	}
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	item, _, err := h.svc.Defer(r.Context(), r.PathValue("queue"), id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, itemResponse{Item: itemToDTO(item)})
}

func (h *Handler) deleteRecent(w http.ResponseWriter, r *http.Request) {
	id, ok := parseItemID(w, r)
	if !ok {
		return
	}
	if _, err := h.svc.Forget(r.Context(), r.PathValue("queue"), id); err != nil {
		// Forget reports ErrNotPending for a row that is not watched; from
		// this route that means the row is not a deletable recent row.
		if errors.Is(err, store.ErrNotPending) {
			apiError{http.StatusConflict, "not_watched", "item is not watched"}.write(w)
			return
		}
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) methodNotAllowed(w http.ResponseWriter, _ *http.Request) {
	apiError{http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed"}.write(w)
}

func parseItemID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		apiError{http.StatusNotFound, "item_not_found", "item not found"}.write(w)
		return 0, false
	}
	return id, true
}

// requireJSONContentType runs before the body is read so a request that is
// not JSON is rejected with 415 even when the body is empty or never arrives.
func requireJSONContentType(r *http.Request) *apiError {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return &apiError{
			status:  http.StatusUnsupportedMediaType,
			code:    "unsupported_media_type",
			message: "Content-Type must be application/json",
		}
	}
	return nil
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) *apiError {
	if apiErr := requireJSONContentType(r); apiErr != nil {
		return apiErr
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return &apiError{
				status:  http.StatusRequestEntityTooLarge,
				code:    "payload_too_large",
				message: "request body exceeds 64 KiB",
			}
		}
		return &apiError{
			status:  http.StatusBadRequest,
			code:    "invalid_json",
			message: "malformed JSON body",
		}
	}
	return nil
}
