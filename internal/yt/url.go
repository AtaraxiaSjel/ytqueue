package yt

import (
	"errors"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ErrInvalidURL reports input that is not a YouTube video URL.
var ErrInvalidURL = errors.New("not a YouTube video URL")

// Video is a parsed YouTube video reference. ID alone is the identity;
// every other query parameter of the source URL is discarded.
type Video struct {
	ID           string
	IsShort      bool
	StartSeconds int
}

// YouTube video IDs use the URL-safe base64 alphabet.
var videoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

var durationPattern = regexp.MustCompile(`^(?:(\d+)[hH])?(?:(\d+)[mM])?(?:(\d+)[sS])?$`)

// ParseURL extracts a video reference from a YouTube URL. It is pure:
// no network access, no host resolution. Time parameters that are
// absent or malformed yield StartSeconds 0 rather than an error.
func ParseURL(raw string) (Video, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Video{}, ErrInvalidURL
	}
	if !strings.Contains(s, "://") && !strings.HasPrefix(s, "//") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return Video{}, ErrInvalidURL
	}
	// Empty scheme means protocol-relative input ("//youtu.be/ID").
	if u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https" {
		return Video{}, ErrInvalidURL
	}

	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	segments := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")

	var id string
	isShort := false
	switch host {
	case "youtu.be":
		if len(segments) != 1 {
			return Video{}, ErrInvalidURL
		}
		id = segments[0]
	case "youtube.com", "m.youtube.com", "music.youtube.com", "youtube-nocookie.com":
		switch segments[0] {
		case "watch":
			if len(segments) != 1 {
				return Video{}, ErrInvalidURL
			}
			id = u.Query().Get("v")
		case "shorts", "embed", "live", "v":
			if len(segments) != 2 {
				return Video{}, ErrInvalidURL
			}
			id = segments[1]
			isShort = segments[0] == "shorts"
		default:
			return Video{}, ErrInvalidURL
		}
	default:
		return Video{}, ErrInvalidURL
	}

	if !videoIDPattern.MatchString(id) {
		return Video{}, ErrInvalidURL
	}

	return Video{ID: id, IsShort: isShort, StartSeconds: parseStart(u.Query())}, nil
}

// parseStart prefers start over t; unparseable values are ignored, which
// keeps a bad time parameter from turning a valid video into an error.
func parseStart(q url.Values) int {
	for _, key := range []string{"start", "t"} {
		if secs, ok := parseDuration(q.Get(key)); ok {
			return secs
		}
	}
	return 0
}

// parseDuration accepts plain seconds ("90") and h/m/s compositions
// ("90s", "1m30s", "1h2m3s"). Values that overflow are rejected so the
// total always fits in int on every platform.
func parseDuration(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(s); err == nil && secs >= 0 {
		return secs, true
	}
	m := durationPattern.FindStringSubmatch(s)
	if m == nil || (m[1] == "" && m[2] == "" && m[3] == "") {
		return 0, false
	}
	units := []struct {
		raw  string
		mult int64
	}{
		{m[1], 3600},
		{m[2], 60},
		{m[3], 1},
	}
	total := int64(0)
	for _, unit := range units {
		if unit.raw == "" {
			continue
		}
		n, err := strconv.ParseInt(unit.raw, 10, 64)
		if err != nil || n > (math.MaxInt32-total)/unit.mult {
			return 0, false
		}
		total += n * unit.mult
	}
	return int(total), true
}
