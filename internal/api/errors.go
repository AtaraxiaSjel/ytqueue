package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/ataraxia/ytqueue/internal/service"
	"github.com/ataraxia/ytqueue/internal/store"
	"github.com/ataraxia/ytqueue/internal/yt"
)

type apiError struct {
	status  int
	code    string
	message string
}

type errorResponse struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e apiError) write(w http.ResponseWriter) {
	writeJSON(w, e.status, errorResponse{Error: errorBody{Code: e.code, Message: e.message}})
}

func writeError(w http.ResponseWriter, err error) {
	mapError(err).write(w)
}

func mapError(err error) apiError {
	switch {
	case errors.Is(err, service.ErrQueueNotFound):
		return apiError{http.StatusNotFound, "queue_not_found", "queue not found"}
	case errors.Is(err, yt.ErrInvalidURL):
		return apiError{http.StatusUnprocessableEntity, "invalid_url", "not a YouTube video URL"}
	case errors.Is(err, store.ErrItemNotFound):
		return apiError{http.StatusNotFound, "item_not_found", "item not found"}
	case errors.Is(err, store.ErrInvalidReason):
		return apiError{http.StatusUnprocessableEntity, "invalid_reason", "reason must be ended or skipped"}
	case errors.Is(err, store.ErrNotWatched):
		return apiError{http.StatusConflict, "not_watched", "item is not watched"}
	case errors.Is(err, store.ErrNotPending):
		return apiError{http.StatusConflict, "not_pending", "item is not pending"}
	default:
		return apiError{http.StatusInternalServerError, "internal_error", err.Error()}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// The status line is already sent, so an encoding failure cannot be
	// reported to the client; DTOs contain only JSON-safe types.
	_ = json.NewEncoder(w).Encode(v)
}
