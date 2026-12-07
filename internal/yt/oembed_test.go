package yt

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// oembedTestClient routes the production https://www.youtube.com/oembed
// request to a local httptest server without a test hook in the client code.
func oembedTestClient(ts *httptest.Server) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		clone := r.Clone(r.Context())
		clone.URL.Scheme = "http"
		clone.URL.Host = strings.TrimPrefix(ts.URL, "http://")
		return http.DefaultTransport.RoundTrip(clone)
	})}
}

func TestFetchOEmbed(t *testing.T) {
	const id = "dQw4w9WgXcQ"
	var gotUserAgent, gotURL, gotFormat string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUserAgent = r.Header.Get("User-Agent")
		gotURL = r.URL.Query().Get("url")
		gotFormat = r.URL.Query().Get("format")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"title":"Never Gonna Give You Up","author_name":"RickAstleyVEVO","thumbnail_url":"https://i.ytimg.com/vi/%s/hqdefault.jpg"}`, id)
	}))
	defer ts.Close()

	got, err := FetchOEmbed(context.Background(), oembedTestClient(ts), id)
	if err != nil {
		t.Fatalf("FetchOEmbed(%q) unexpected error: %v", id, err)
	}
	want := OEmbed{
		Title:        "Never Gonna Give You Up",
		AuthorName:   "RickAstleyVEVO",
		ThumbnailURL: "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg",
	}
	if got != want {
		t.Fatalf("FetchOEmbed(%q) = %+v, want %+v", id, got, want)
	}
	if wantURL := "https://www.youtube.com/watch?v=" + id; gotURL != wantURL {
		t.Errorf("oEmbed url param = %q, want %q", gotURL, wantURL)
	}
	if gotFormat != "json" {
		t.Errorf("oEmbed format param = %q, want json", gotFormat)
	}
	if gotUserAgent == "" {
		t.Error("oEmbed request has no User-Agent header")
	}
}

func TestFetchOEmbedFailures(t *testing.T) {
	const id = "dQw4w9WgXcQ"
	tests := []struct {
		name    string
		handler http.HandlerFunc
		ctx     func() (context.Context, context.CancelFunc)
	}{
		{"404", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}, nil},
		{"401", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}, nil},
		{"html instead of json", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, "<html>Video unavailable</html>")
		}, nil},
		{"non-https thumbnail", func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"title":"x","thumbnail_url":"http://i.ytimg.com/vi/x/hqdefault.jpg"}`)
		}, nil},
		{"body over 1 MiB", func(w http.ResponseWriter, r *http.Request) {
			w.Write(make([]byte, oEmbedBodyLimit+1))
		}, nil},
		{"caller deadline wins", func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 50*time.Millisecond)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(tt.handler)
			defer ts.Close()

			ctx, cancel := context.Background(), func() {}
			if tt.ctx != nil {
				ctx, cancel = tt.ctx()
			}
			got, err := FetchOEmbed(ctx, oembedTestClient(ts), id)
			cancel()
			if !errors.Is(err, ErrOEmbed) {
				t.Fatalf("FetchOEmbed(%q) error = %v, want ErrOEmbed", id, err)
			}
			if got != (OEmbed{}) {
				t.Fatalf("FetchOEmbed(%q) = %+v alongside error, want zero OEmbed", id, got)
			}
		})
	}
}

func TestFetchOEmbedInvalidVideoID(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected HTTP request for invalid ID: %s", r.URL)
		return nil, errors.New("no requests expected")
	})}

	got, err := FetchOEmbed(context.Background(), client, "short")
	if !errors.Is(err, ErrOEmbed) {
		t.Fatalf("FetchOEmbed error = %v, want ErrOEmbed", err)
	}
	if got != (OEmbed{}) {
		t.Fatalf("FetchOEmbed = %+v alongside error, want zero OEmbed", got)
	}
}
