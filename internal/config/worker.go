package config

import (
	"errors"
	"strconv"
	"time"
)

type Worker struct {
	Count   int
	Timeout time.Duration
}

func LoadWorker() (Worker, error) {
	n, err := strconv.Atoi(envOrDefault("WORKER_COUNT", "4"))
	if err != nil || n < 1 || n > 64 {
		return Worker{}, errors.New("WORKER_COUNT must be between 1 and 64")
	}
	timeout, err := time.ParseDuration(envOrDefault("JOB_TIMEOUT", "5s"))
	if err != nil || timeout <= 0 {
		return Worker{}, errors.New("JOB_TIMEOUT must be a positive duration")
	}
	return Worker{n, timeout}, nil
}
