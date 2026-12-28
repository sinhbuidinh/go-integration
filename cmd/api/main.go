package main

import (
	"context"
	"errors"
	"fmt"
	"integration-hub/internal/obs"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"integration-hub/internal/api"
	"integration-hub/internal/bootstrap"
	"integration-hub/internal/config"
)

func main() {
	bootstrap.Main("api", run)
}

func run(ctx context.Context) error {
	cfg, err := config.LoadAPI()
	if err != nil {
		return fmt.Errorf("load API configuration: %w", err)
	}

	poolConfig, err := pgxpool.ParseConfig("")
	if err != nil {
		return errors.New("invalid database configuration")
	}
	poolConfig.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return errors.New("cannot initialize database pool")
	}
	defer pool.Close()
	handler, err := api.New(pool, []byte(os.Getenv("WEBHOOK_KEY")))
	if err != nil {
		return err
	}
	logger := bootstrap.Logger("api", cfg.LogLevel)
	stop, err := obs.Run(ctx, "api", pool, logger, nil)
	if err != nil {
		return err
	}
	defer stop()
	listener, err := net.Listen("tcp", cfg.Address)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Address, err)
	}

	server := &http.Server{
		Handler:           handler,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
	}
	served := make(chan error, 1)
	go func() {
		served <- server.Serve(listener)
	}()
	logger.Info("API listening", "address", listener.Addr().String())

	select {
	case err := <-served:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return fmt.Errorf("shut down HTTP server: %w", err)
		}
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serve HTTP: %w", err)
		}
		logger.Info("API stopped")
		return nil
	}
}
