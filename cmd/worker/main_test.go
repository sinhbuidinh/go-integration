package main

import (
	"context"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	t.Setenv("LOG_LEVEL", "INFO")
	t.Setenv("HTTP_PORT", "invalid")
	if err := run(ctx); err != nil {
		t.Fatalf("run() = %v; want clean shutdown", err)
	}

	t.Setenv("LOG_LEVEL", "invalid")
	if err := run(ctx); err == nil || !strings.Contains(err.Error(), "LOG_LEVEL") {
		t.Fatalf("run() = %v; want LOG_LEVEL error", err)
	}
}
