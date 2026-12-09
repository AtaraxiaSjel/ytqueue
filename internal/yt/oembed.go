package yt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// ErrOEmbed reports that video metadata could not be fetched. Callers
// substitute fallback metadata instead of distinguishing error kinds.
var ErrOEmbed = errors.New("oEmbed metadata unavailable")

// OEmbed is the subset of YouTube's oEmbed response the queue uses.
type OEmbed struct {
	Title        string `json:"title"`
	AuthorName   string `json:"author_name"`
	ThumbnailURL string `json:"thumbnail_url"`
}

const (
	oEmbedTimeout   = 5 * time.Second
	oEmbedBodyLimit = 1 << 20
	userAgent       = "Mozilla/5.0 (compatible; ytqueue/1.0)"
)

// FetchOEmbed fetches title, author, and thumbnail for a parsed video
// ID. Every failure — transport, status, body size, JSON, or a
// non-HTTPS thumbnail — returns an error wrapping ErrOEmbed with a
// zero OEmbed, so callers never need to inspect partial results.
func FetchOEmbed(ctx context.Context, client *http.Client, videoID string) (OEmbed, error) {
	if !videoIDPattern.MatchString(videoID) {
		return OEmbed{}, fmt.Errorf("%w: invalid video ID %q", ErrOEmbed, videoID)
	}

	ctx, cancel := context.WithTimeout(ctx, oEmbedTimeout)
	defer cancel()

	q := url.Values{
		"url":    {"https://www.youtube.com/watch?v=" + videoID},
		"format": {"json"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.youtube.com/oembed?"+q.Encode(), nil)
	if err != nil {
		return OEmbed{}, fmt.Errorf("%w: build request: %v", ErrOEmbed, err)
	}
	// YouTube answers the default Go User-Agent with 403.
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return OEmbed{}, fmt.Errorf("%w: fetch: %v", ErrOEmbed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return OEmbed{}, fmt.Errorf("%w: status %d", ErrOEmbed, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, oEmbedBodyLimit+1))
	if err != nil {
		return OEmbed{}, fmt.Errorf("%w: read body: %v", ErrOEmbed, err)
	}
	if len(body) > oEmbedBodyLimit {
		return OEmbed{}, fmt.Errorf("%w: body exceeds %d bytes", ErrOEmbed, oEmbedBodyLimit)
	}

	var meta OEmbed
	if err := json.Unmarshal(body, &meta); err != nil {
		// YouTube answers some errors with an HTML page; that lands here too.
		return OEmbed{}, fmt.Errorf("%w: decode JSON: %v", ErrOEmbed, err)
	}
	if tu, err := url.Parse(meta.ThumbnailURL); err != nil || tu.Scheme != "https" {
		return OEmbed{}, fmt.Errorf("%w: thumbnail URL is not HTTPS", ErrOEmbed)
	}
	return meta, nil
}
