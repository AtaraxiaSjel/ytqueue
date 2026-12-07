package yt

import (
	"errors"
	"testing"
)

func TestParseURL(t *testing.T) {
	const id = "dQw4w9WgXcQ"
	tests := []struct {
		name    string
		raw     string
		want    Video
		wantErr bool
	}{
		{"youtu.be with t seconds", "https://youtu.be/dQw4w9WgXcQ?t=90", Video{ID: id, StartSeconds: 90}, false},
		{"watch with start duration", "https://www.youtube.com/watch?v=dQw4w9WgXcQ&start=1m30s", Video{ID: id, StartSeconds: 90}, false},
		{"shorts with h/m/s duration", "https://www.youtube.com/shorts/dQw4w9WgXcQ?t=1h2m3s", Video{ID: id, IsShort: true, StartSeconds: 3723}, false},
		{"music.youtube.com watch", "https://music.youtube.com/watch?v=dQw4w9WgXcQ", Video{ID: id}, false},
		{"youtube-nocookie embed", "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", Video{ID: id}, false},
		{"scheme-less", "youtu.be/dQw4w9WgXcQ", Video{ID: id}, false},
		{"protocol-relative", "//youtu.be/dQw4w9WgXcQ", Video{ID: id}, false},
		{"surrounding whitespace", "  https://m.youtube.com/watch?v=dQw4w9WgXcQ\t", Video{ID: id}, false},
		{"bare youtube.com", "https://youtube.com/watch?v=dQw4w9WgXcQ", Video{ID: id}, false},
		{"live with time", "https://youtube.com/live/dQw4w9WgXcQ?t=90", Video{ID: id, StartSeconds: 90}, false},
		{"v path form", "https://youtube.com/v/dQw4w9WgXcQ", Video{ID: id}, false},
		{"si discarded", "https://youtu.be/dQw4w9WgXcQ?si=abc123xyz&t=45", Video{ID: id, StartSeconds: 45}, false},
		{"embed is not short", "https://youtube.com/embed/dQw4w9WgXcQ", Video{ID: id}, false},

		{"playlist without v", "https://www.youtube.com/playlist?list=PLxyz123", Video{}, true},
		{"watch without v", "https://youtube.com/watch?list=PLxyz123", Video{}, true},
		{"clip", "https://www.youtube.com/clip/UglyClipToken123", Video{}, true},
		{"non-YouTube host", "https://vimeo.com/dQw4w9WgXcQ", Video{}, true},
		{"id too short", "https://youtu.be/dQw4w9WgX", Video{}, true},
		{"id too long", "https://youtu.be/dQw4w9WgXcQQ", Video{}, true},
		{"id bad charset", "https://youtu.be/dQw4w9WgXc!", Video{}, true},
		{"extra path segment", "https://youtube.com/embed/dQw4w9WgXcQ/foo", Video{}, true},
		{"non-http scheme", "ftp://youtu.be/dQw4w9WgXcQ", Video{}, true},
		{"empty input", "   ", Video{}, true},

		{"t negative ignored", "https://youtu.be/dQw4w9WgXcQ?t=-5", Video{ID: id}, false},
		{"t junk ignored", "https://youtu.be/dQw4w9WgXcQ?t=abc", Video{ID: id}, false},
		{"t overflow ignored", "https://youtu.be/dQw4w9WgXcQ?t=99999999999999999999", Video{ID: id}, false},
		{"t with s suffix", "https://youtu.be/dQw4w9WgXcQ?t=90s", Video{ID: id, StartSeconds: 90}, false},
		{"start wins over t", "https://youtube.com/watch?v=dQw4w9WgXcQ&start=30&t=90", Video{ID: id, StartSeconds: 30}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseURL(tt.raw)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidURL) {
					t.Fatalf("ParseURL(%q) error = %v, want ErrInvalidURL", tt.raw, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseURL(%q) unexpected error: %v", tt.raw, err)
			}
			if got != tt.want {
				t.Fatalf("ParseURL(%q) = %+v, want %+v", tt.raw, got, tt.want)
			}
		})
	}
}
