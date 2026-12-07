package api

import (
	"crypto/subtle"
	"net/http"
)

// RequireExtToken guards the extension API subtree with a shared token. An
// empty token leaves the subtree open.
func RequireExtToken(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := []byte(r.Header.Get("X-Ext-Token"))
		if subtle.ConstantTimeCompare(header, []byte(token)) != 1 {
			// Deliberately no WWW-Authenticate header: browsers turn a 401
			// carrying it into a basic-auth prompt rather than showing the
			// JSON error to the extension.
			apiError{http.StatusUnauthorized, "ext_token_required", "valid X-Ext-Token header required"}.write(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) RegisterExt(mux *http.ServeMux, token string) {
	ext := http.NewServeMux()
	ext.HandleFunc("GET /api/ext/queues", h.listQueues)
	ext.HandleFunc("/api/ext/queues", h.methodNotAllowed)
	ext.HandleFunc("POST /api/ext/queues/{queue}/items", h.addItem)
	ext.HandleFunc("/api/ext/queues/{queue}/items", h.methodNotAllowed)
	// The outer subtree pattern forwards the full path, so the inner mux
	// patterns include the /api/ext prefix.
	mux.Handle("/api/ext/", RequireExtToken(token, ext))
}
