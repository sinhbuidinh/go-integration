package worker

import (
	"context"
	"errors"
	"sync"
	"time"
)

type Job struct{ EventID int64 }
type Handler func(context.Context, Job) error

type Stats struct {
	Submitted, Started, Succeeded, Failed, Skipped, Canceled, Peak int
}

type Pool struct {
	count   int
	timeout time.Duration
	handle  Handler
}

func New(count int, timeout time.Duration, handle Handler) (*Pool, error) {
	if count < 1 || timeout <= 0 || handle == nil {
		return nil, errors.New("worker count and timeout must be positive and handler is required")
	}
	return &Pool{count, timeout, handle}, nil
}

// Run owns the queue for one batch. A normal close drains it. Cancellation
// stops admission and signals active handlers, which must respect ctx.
func (p *Pool) Run(ctx context.Context, batch []Job) Stats {
	var stats Stats
	if len(batch) == 0 || ctx.Err() != nil {
		return stats
	}
	n := min(p.count, len(batch))
	jobs := make(chan Job, n)
	var wg sync.WaitGroup
	var mu sync.Mutex
	active := 0
	for range n {
		wg.Go(func() {
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				active++
				stats.Started++
				stats.Peak = max(stats.Peak, active)
				mu.Unlock()

				jobCtx, cancel := context.WithTimeout(ctx, p.timeout)
				err := p.handle(jobCtx, job)
				cancel()

				mu.Lock()
				active--
				switch {
				case err == nil:
					stats.Succeeded++
				case errors.Is(err, errSkipped):
					stats.Skipped++
				case errors.Is(err, context.Canceled):
					stats.Canceled++
				default:
					stats.Failed++
				}
				mu.Unlock()
				// Do not free another queue slot after a canceled handler.
				if ctx.Err() != nil {
					return
				}
			}
		})
	}
submit:
	for _, job := range batch {
		select {
		case <-ctx.Done():
			break submit
		case jobs <- job:
			stats.Submitted++
		}
	}
	close(jobs)
	wg.Wait()
	return stats
}
