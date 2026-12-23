package config

import (
	"log/slog"
	"os"
	"strings"
	"testing"
)

func TestLoadAPIDefaults(t *testing.T) {
	for _, key := range []string{"HTTP_HOST", "HTTP_PORT", "LOG_LEVEL"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	got, err := LoadAPI()
	want := API{Address: "127.0.0.1:8080", LogLevel: slog.LevelInfo}
	if err != nil || got != want {
		t.Fatalf("LoadAPI() = %+v, %v; want %+v", got, err, want)
	}
}

func TestLoadAPIOverrides(t *testing.T) {
	t.Setenv("HTTP_HOST", "::1")
	t.Setenv("HTTP_PORT", "65535")
	t.Setenv("LOG_LEVEL", "debug")
	got, err := LoadAPI()
	want := API{Address: "[::1]:65535", LogLevel: slog.LevelDebug}
	if err != nil || got != want {
		t.Fatalf("LoadAPI() = %+v, %v; want %+v", got, err, want)
	}
}

func TestLoadAPIRejectsInvalidConfig(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"HTTP_PORT", ""},
		{"HTTP_PORT", "0"},
		{"HTTP_PORT", "65536"},
		{"HTTP_PORT", "abc"},
		{"HTTP_HOST", "[::1]"},
		{"HTTP_HOST", "localhost:8080"},
		{"LOG_LEVEL", "verbose"},
	} {
		t.Run(tc.key+"/"+tc.value, func(t *testing.T) {
			t.Setenv("HTTP_HOST", "localhost")
			t.Setenv("HTTP_PORT", "8080")
			t.Setenv("LOG_LEVEL", "INFO")
			t.Setenv(tc.key, tc.value)
			if _, err := LoadAPI(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("LoadAPI() error = %v; want %s error", err, tc.key)
			}
		})
	}
}

func TestWorkerConfig(t *testing.T) {
	t.Setenv("WORKER_COUNT", "0")
	if _, err := LoadWorker(); err == nil {
		t.Fatal("accepted zero workers")
	}
	t.Setenv("WORKER_COUNT", "20")
	t.Setenv("JOB_TIMEOUT", "-1s")
	if _, err := LoadWorker(); err == nil {
		t.Fatal("accepted negative timeout")
	}
	t.Setenv("JOB_TIMEOUT", "3s")
	if cfg, err := LoadWorker(); err != nil || cfg.Count != 20 || cfg.Timeout.String() != "3s" {
		t.Fatal(cfg, err)
	}
}
