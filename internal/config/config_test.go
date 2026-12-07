package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mapGetenv(env map[string]string) func(string) string {
	return func(key string) string { return env[key] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(nil, mapGetenv(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		Addr:        "127.0.0.1:8080",
		DBPath:      "./ytqueue.db",
		Queues:      []Queue{{ID: "sender", Label: "Sender"}, {ID: "viewer", Label: "Viewer"}},
		RecentLimit: 20,
		ExtToken:    "",
		LogLevel:    "info",
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("Load() = %#v, want %#v", cfg, want)
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	env := map[string]string{
		"YTQ_ADDR":         "0.0.0.0:9000",
		"YTQ_DB":           "/var/lib/ytqueue.db",
		"YTQ_RECENT_LIMIT": "5",
		"YTQ_LOG_LEVEL":    "debug",
	}

	cfg, err := Load(nil, mapGetenv(env))
	if err != nil {
		t.Fatalf("Load with env: %v", err)
	}
	if cfg.Addr != "0.0.0.0:9000" {
		t.Errorf("Addr = %q, want %q", cfg.Addr, "0.0.0.0:9000")
	}
	if cfg.DBPath != "/var/lib/ytqueue.db" {
		t.Errorf("DBPath = %q, want %q", cfg.DBPath, "/var/lib/ytqueue.db")
	}
	if cfg.RecentLimit != 5 {
		t.Errorf("RecentLimit = %d, want 5", cfg.RecentLimit)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "debug")
	}

	cfg, err = Load([]string{
		"--addr", "10.0.0.1:1234",
		"--db", "flag.db",
		"--recent-limit", "7",
		"--log-level", "warn",
	}, mapGetenv(env))
	if err != nil {
		t.Fatalf("Load with env and flags: %v", err)
	}
	if cfg.Addr != "10.0.0.1:1234" {
		t.Errorf("Addr = %q, want %q", cfg.Addr, "10.0.0.1:1234")
	}
	if cfg.DBPath != "flag.db" {
		t.Errorf("DBPath = %q, want %q", cfg.DBPath, "flag.db")
	}
	if cfg.RecentLimit != 7 {
		t.Errorf("RecentLimit = %d, want 7", cfg.RecentLimit)
	}
	if cfg.LogLevel != "warn" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "warn")
	}
}

func TestQueueFlagsReplaceEnv(t *testing.T) {
	t.Run("flags replace env", func(t *testing.T) {
		env := map[string]string{"YTQ_QUEUES": "a:Alpha"}
		cfg, err := Load([]string{"--queue", "x:X", "--queue", "y:Y"}, mapGetenv(env))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		want := []Queue{{ID: "x", Label: "X"}, {ID: "y", Label: "Y"}}
		if !reflect.DeepEqual(cfg.Queues, want) {
			t.Fatalf("Queues = %#v, want %#v", cfg.Queues, want)
		}
	})

	t.Run("flags ignore invalid env", func(t *testing.T) {
		env := map[string]string{"YTQ_QUEUES": "not-valid"}
		cfg, err := Load([]string{"--queue", "x:X"}, mapGetenv(env))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		want := []Queue{{ID: "x", Label: "X"}}
		if !reflect.DeepEqual(cfg.Queues, want) {
			t.Fatalf("Queues = %#v, want %#v", cfg.Queues, want)
		}
	})

	t.Run("env comma list", func(t *testing.T) {
		env := map[string]string{"YTQ_QUEUES": "a:Alpha,b:Beta"}
		cfg, err := Load(nil, mapGetenv(env))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		want := []Queue{{ID: "a", Label: "Alpha"}, {ID: "b", Label: "Beta"}}
		if !reflect.DeepEqual(cfg.Queues, want) {
			t.Fatalf("Queues = %#v, want %#v", cfg.Queues, want)
		}
	})

	t.Run("env label with colon", func(t *testing.T) {
		env := map[string]string{"YTQ_QUEUES": "a:La:bel"}
		if _, err := Load(nil, mapGetenv(env)); err == nil {
			t.Fatal("Load() = nil error, want error for env label containing ':'")
		}
	})
}

func TestParseQueueSpec(t *testing.T) {
	tests := []struct {
		name    string
		spec    string
		want    Queue
		wantErr bool
	}{
		{"utf8 label", "sender:Отправитель", Queue{ID: "sender", Label: "Отправитель"}, false},
		{"label with colon and comma", "a:x:y,z", Queue{ID: "a", Label: "x:y,z"}, false},
		{"leading dash id", "-bad:x", Queue{}, true},
		{"uppercase id", "Bad:x", Queue{}, true},
		{"long id", strings.Repeat("a", 33) + ":x", Queue{}, true},
		{"id charset", "a!b:x", Queue{}, true},
		{"empty label", "a:", Queue{}, true},
		{"missing colon", "abc", Queue{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseQueueSpec(tt.spec)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseQueueSpec(%q) = %#v, want error", tt.spec, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseQueueSpec(%q): %v", tt.spec, err)
			}
			if got != tt.want {
				t.Fatalf("parseQueueSpec(%q) = %#v, want %#v", tt.spec, got, tt.want)
			}
		})
	}
}

func TestLoadQueueErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		env  map[string]string
	}{
		{
			name: "duplicate ids via flags",
			args: []string{"--queue", "x:A", "--queue", "x:B"},
		},
		{
			name: "duplicate ids via env",
			env:  map[string]string{"YTQ_QUEUES": "x:A,x:B"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Load(tt.args, mapGetenv(tt.env)); err == nil {
				t.Fatal("Load() = nil error, want error for duplicate queue ids")
			}
		})
	}
}

func TestLoadToken(t *testing.T) {
	t.Run("file wins over env", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(path, []byte("secret\n"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		env := map[string]string{
			"EXT_TOKEN_FILE": path,
			"EXT_TOKEN":      "envtok",
		}
		cfg, err := Load(nil, mapGetenv(env))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.ExtToken != "secret" {
			t.Fatalf("ExtToken = %q, want %q", cfg.ExtToken, "secret")
		}
	})

	t.Run("env token trimmed", func(t *testing.T) {
		env := map[string]string{"EXT_TOKEN": " tok "}
		cfg, err := Load(nil, mapGetenv(env))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.ExtToken != "tok" {
			t.Fatalf("ExtToken = %q, want %q", cfg.ExtToken, "tok")
		}
	})

	t.Run("missing file", func(t *testing.T) {
		env := map[string]string{"EXT_TOKEN_FILE": filepath.Join(t.TempDir(), "absent")}
		if _, err := Load(nil, mapGetenv(env)); err == nil {
			t.Fatal("Load() = nil error, want error for missing token file")
		}
	})

	t.Run("two lines", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(path, []byte("a\nb\n"), 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		env := map[string]string{"EXT_TOKEN_FILE": path}
		if _, err := Load(nil, mapGetenv(env)); err == nil {
			t.Fatal("Load() = nil error, want error for multi-line token file")
		}
	})

	t.Run("empty token", func(t *testing.T) {
		cfg, err := Load(nil, mapGetenv(nil))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.ExtToken != "" {
			t.Fatalf("ExtToken = %q, want empty", cfg.ExtToken)
		}
	})
}

func TestLoadMiscErrors(t *testing.T) {
	t.Run("version", func(t *testing.T) {
		cfg, err := Load([]string{"--version"}, mapGetenv(nil))
		if !errors.Is(err, ErrVersion) {
			t.Fatalf("Load(--version) error = %v, want ErrVersion", err)
		}
		if !reflect.DeepEqual(cfg, Config{}) {
			t.Fatalf("Load(--version) = %#v, want zero Config", cfg)
		}
	})

	tests := []struct {
		name string
		args []string
	}{
		{"unknown flag", []string{"--nope"}},
		{"bad log level", []string{"--log-level", "loud"}},
		{"bad recent limit", []string{"--recent-limit", "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Load(tt.args, mapGetenv(nil)); err == nil {
				t.Fatalf("Load(%v) = nil error, want error", tt.args)
			}
		})
	}
}
