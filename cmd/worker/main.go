package main

import (
	"context"
	"errors"
	"fmt"
	"integration-hub/internal/obs"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"integration-hub/internal/bootstrap"
	"integration-hub/internal/config"
	"integration-hub/internal/worker"
)

func main() { bootstrap.Main("worker", run) }

func run(ctx context.Context) error {
	level, err := config.LoadLogLevel()
	if err != nil {
		return fmt.Errorf("load worker configuration: %w", err)
	}
	cfg, err := config.LoadWorker()
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	logger := bootstrap.Logger("worker", level)
	dbConfig, err := pgxpool.ParseConfig("")
	if err != nil {
		return errors.New("invalid database configuration")
	}
	dbConfig.MaxConns = int32(cfg.Count) + 1 // Reserve capacity for the publisher.
	dbConfig.ConnConfig.ConnectTimeout = 3 * time.Second
	db, err := pgxpool.NewWithConfig(ctx, dbConfig)
	if err != nil {
		return errors.New("cannot initialize database pool")
	}
	var health worker.Health
	stop, err := obs.Run(ctx, "worker", db, logger, health.Probes(ctx, db))
	if err != nil {
		db.Close()
		return err
	}
	defer stop()
	logger.Info("worker started", "workers", cfg.Count, "timeout", cfg.Timeout)
	done := make(chan error, 1)
	go func() {
		err := health.Serve(ctx, db, logger, cfg.Count, cfg.Timeout)
		db.Close()
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		logger.Info("worker stopped")
		return err
	case <-time.After(5 * time.Second):
		return errors.New("worker shutdown exceeded 5 seconds")
	}
}
