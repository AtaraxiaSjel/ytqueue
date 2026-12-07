package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ataraxia/ytqueue/internal/config"
	"github.com/ataraxia/ytqueue/internal/service"
	"github.com/ataraxia/ytqueue/internal/store"
)

const (
	extOpenID = "extopenaaa1"
	extUIID   = "uiopenaaaa1"
	extTokID  = "exttokenaa1"
	extTok2ID = "exttokenbb1"
	extFileID = "extfileaaa1"
	extUI2ID  = "uiunaffaaa1"
)

func newExtMux(t *testing.T, token string) *http.ServeMux {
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
	queues := []config.Queue{{ID: "sender", Label: "Sender"}, {ID: "viewer", Label: "Viewer"}}
	svc := service.NewService(st, service.NewBroker(), queues, 20, stubClient())
	mux := &http.ServeMux{}
	h := New(svc)
	h.Register(mux)
	h.RegisterExt(mux, token)
	return mux
}

func doExt(t *testing.T, mux *http.ServeMux, method, path, body, contentType, token string) *httptest.ResponseRecorder {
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
	if token != "" {
		r.Header.Set("X-Ext-Token", token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	return rec
}

func decodeRawObject(t *testing.T, rec *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw body %q: %v", rec.Body.String(), err)
	}
	return raw
}

func rawKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func nestedRawObject(t *testing.T, raw map[string]json.RawMessage, field string) map[string]json.RawMessage {
	t.Helper()
	var nested map[string]json.RawMessage
	if err := json.Unmarshal(raw[field], &nested); err != nil {
		t.Fatalf("decode %q object: %v", field, err)
	}
	return nested
}

func assertNoWWWAuthenticate(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Values("WWW-Authenticate"); len(got) != 0 {
		t.Fatalf("WWW-Authenticate = %v, want absent", got)
	}
}

func TestExtOpen(t *testing.T) {
	mux := newExtMux(t, "")

	uiList := do(t, mux, http.MethodGet, "/api/queues", "", "")
	if uiList.Code != http.StatusOK {
		t.Fatalf("UI list: status = %d, want 200 (body %q)", uiList.Code, uiList.Body.String())
	}
	extList := do(t, mux, http.MethodGet, "/api/ext/queues", "", "")
	if extList.Code != http.StatusOK {
		t.Fatalf("ext list: status = %d, want 200 (body %q)", extList.Code, extList.Body.String())
	}
	if got := extList.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("ext list Content-Type = %q, want JSON", got)
	}

	uiRaw := decodeRawObject(t, uiList)
	extRaw := decodeRawObject(t, extList)
	if !reflect.DeepEqual(rawKeys(extRaw), rawKeys(uiRaw)) {
		t.Fatalf("ext list keys = %v, want UI keys %v", rawKeys(extRaw), rawKeys(uiRaw))
	}
	var uiQueues, extQueues []queueDTO
	if err := json.Unmarshal(uiRaw["queues"], &uiQueues); err != nil {
		t.Fatalf("decode UI queues: %v", err)
	}
	if err := json.Unmarshal(extRaw["queues"], &extQueues); err != nil {
		t.Fatalf("decode ext queues: %v", err)
	}
	wantQueues := []queueDTO{
		{ID: "sender", Label: "Sender"},
		{ID: "viewer", Label: "Viewer"},
	}
	if !reflect.DeepEqual(extQueues, wantQueues) {
		t.Fatalf("ext queues = %+v, want %+v", extQueues, wantQueues)
	}
	if !reflect.DeepEqual(extQueues, uiQueues) {
		t.Fatalf("ext queues = %+v, want UI queues %+v", extQueues, uiQueues)
	}

	extAdd := do(t, mux, http.MethodPost, "/api/ext/queues/sender/items", `{"url":"`+videoURL(extOpenID)+`"}`, "application/json")
	if extAdd.Code != http.StatusCreated {
		t.Fatalf("ext add: status = %d, want 201 (body %q)", extAdd.Code, extAdd.Body.String())
	}
	uiAdd := doJSON(t, mux, http.MethodPost, "/api/queues/viewer/items", `{"url":"`+videoURL(extUIID)+`"}`)
	if uiAdd.Code != http.StatusCreated {
		t.Fatalf("UI add: status = %d, want 201 (body %q)", uiAdd.Code, uiAdd.Body.String())
	}

	extAddRaw := decodeRawObject(t, extAdd)
	uiAddRaw := decodeRawObject(t, uiAdd)
	if !reflect.DeepEqual(rawKeys(extAddRaw), rawKeys(uiAddRaw)) {
		t.Fatalf("ext add keys = %v, want UI add keys %v", rawKeys(extAddRaw), rawKeys(uiAddRaw))
	}
	extItemRaw := nestedRawObject(t, extAddRaw, "item")
	uiItemRaw := nestedRawObject(t, uiAddRaw, "item")
	if !reflect.DeepEqual(rawKeys(extItemRaw), rawKeys(uiItemRaw)) {
		t.Fatalf("ext item keys = %v, want UI item keys %v", rawKeys(extItemRaw), rawKeys(uiItemRaw))
	}

	added := decodeResponse[addResponse](t, extAdd)
	if added.Item.VideoID != extOpenID || added.Item.Title != testTitle || added.Item.Author != testAuthor {
		t.Fatalf("ext add item = %+v, want stub metadata for %s", added.Item, extOpenID)
	}
	if added.Duplicate || added.Reactivated || added.Warning != nil {
		t.Fatalf("ext add flags = duplicate %v, reactivated %v, warning %v; want clean add", added.Duplicate, added.Reactivated, added.Warning)
	}
	if _, err := time.Parse(time.RFC3339, added.Item.AddedAt); err != nil {
		t.Fatalf("ext add addedAt %q: %v", added.Item.AddedAt, err)
	}
}

func TestExtOpenStillRequiresJSON(t *testing.T) {
	mux := newExtMux(t, "")

	rec := do(t, mux, http.MethodPost, "/api/ext/queues/sender/items", `{"url":"`+videoURL(extOpenID)+`"}`, "text/plain")
	assertError(t, rec, http.StatusUnsupportedMediaType, "unsupported_media_type")
}

func TestExtToken(t *testing.T) {
	mux := newExtMux(t, "tok")

	rec := doExt(t, mux, http.MethodGet, "/api/ext/queues", "", "", "tok")
	if rec.Code != http.StatusOK {
		t.Fatalf("list with token: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	rec = doExt(t, mux, http.MethodPost, "/api/ext/queues/sender/items", `{"url":"`+videoURL(extTokID)+`"}`, "application/json", "tok")
	if rec.Code != http.StatusCreated {
		t.Fatalf("add with token: status = %d, want 201 (body %q)", rec.Code, rec.Body.String())
	}

	rec = doExt(t, mux, http.MethodGet, "/api/ext/queues", "", "", "tok2")
	assertError(t, rec, http.StatusUnauthorized, "ext_token_required")
	assertNoWWWAuthenticate(t, rec)

	rec = doExt(t, mux, http.MethodPost, "/api/ext/queues/sender/items", `{"url":"`+videoURL(extTok2ID)+`"}`, "application/json", "tok2")
	assertError(t, rec, http.StatusUnauthorized, "ext_token_required")
	assertNoWWWAuthenticate(t, rec)

	rec = doExt(t, mux, http.MethodGet, "/api/ext/queues", "", "", "")
	assertError(t, rec, http.StatusUnauthorized, "ext_token_required")
	assertNoWWWAuthenticate(t, rec)

	rec = doExt(t, mux, http.MethodPost, "/api/ext/queues/sender/items", `{"url":"`+videoURL(extTok2ID)+`"}`, "application/json", "")
	assertError(t, rec, http.StatusUnauthorized, "ext_token_required")
	assertNoWWWAuthenticate(t, rec)
}

func TestExtTokenTrimmedFromFile(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "ext-token")
	if err := os.WriteFile(tokenPath, []byte("tok\n"), 0o600); err != nil {
		t.Fatalf("write token file: %v", err)
	}
	getenv := func(key string) string {
		if key == "EXT_TOKEN_FILE" {
			return tokenPath
		}
		return ""
	}
	cfg, err := config.Load(nil, getenv)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.ExtToken != "tok" {
		t.Fatalf("ExtToken = %q, want %q", cfg.ExtToken, "tok")
	}

	mux := newExtMux(t, cfg.ExtToken)
	rec := doExt(t, mux, http.MethodPost, "/api/ext/queues/viewer/items", `{"url":"`+videoURL(extFileID)+`"}`, "application/json", "tok")
	if rec.Code != http.StatusCreated {
		t.Fatalf("add with file token: status = %d, want 201 (body %q)", rec.Code, rec.Body.String())
	}
}

func TestUIRoutesUnaffected(t *testing.T) {
	mux := newExtMux(t, "tok")

	rec := do(t, mux, http.MethodGet, "/api/queues", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("UI list: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	rec = do(t, mux, http.MethodGet, "/api/queues/sender", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("UI snapshot: status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, mux, http.MethodPost, "/api/queues/sender/items", `{"url":"`+videoURL(extUI2ID)+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("UI add: status = %d, want 201 (body %q)", rec.Code, rec.Body.String())
	}
}

func TestExtMethodNotAllowed(t *testing.T) {
	mux := newExtMux(t, "")

	rec := do(t, mux, http.MethodGet, "/api/ext/queues/sender/items", "", "")
	assertError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
}
