package bootstrap

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Main owns process setup and the exit status shared by both executables.
func Main(service string, run func(context.Context) error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Bound cleanup even if a pool is waiting for a leaked connection.
	disarm := context.AfterFunc(ctx, func() {
		time.Sleep(10 * time.Second)
		Logger(service, slog.LevelError).Error("shutdown deadline exceeded")
		os.Exit(1)
	})
	err := run(ctx)
	disarm()
	stop()
	if err != nil {
		Logger(service, slog.LevelError).Error("process failed", "error", err)
		os.Exit(1)
	}
}

func Logger(service string, level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})).
		With("service", service)
}
