package main

import (
	"context"
	"fmt"

	"integration-hub/internal/bootstrap"
	"integration-hub/internal/config"
)

func main() {
	bootstrap.Main("worker", run)
}

func run(ctx context.Context) error {
	level, err := config.LoadLogLevel()
	if err != nil {
		return fmt.Errorf("load worker configuration: %w", err)
	}
	logger := bootstrap.Logger("worker", level)
	logger.Info("worker started")
	<-ctx.Done()
	logger.Info("worker stopped")
	return nil
}
