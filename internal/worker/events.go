package worker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

var errSkipped = errors.New("event already handled")

type Database interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func pending(ctx context.Context, db Database, after int64, limit int) ([]Job, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	rows, err := db.Query(ctx, `SELECT id FROM events WHERE status='received' AND id>$1 ORDER BY id LIMIT $2`, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Job])
}

// The conditional update is the entire processing operation. Concurrent
// workers cannot commit a second transition for the same received event.
func process(ctx context.Context, db Database, job Job) error {
	var status string
	err := db.QueryRow(ctx, `UPDATE events SET status=CASE
 WHEN payload->>'id'=provider_event_id AND payload->>'type'=event_type
 AND jsonb_typeof(payload->'data')='object'
 THEN 'processed' ELSE 'failed' END
 WHERE id=$1 AND status='received' RETURNING status`, job.EventID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return errSkipped
	}
	if err != nil {
		return err
	}
	if status == "failed" {
		return errors.New("invalid stored event")
	}
	return nil
}

func Serve(ctx context.Context, db Database, log *slog.Logger, count int, timeout time.Duration) error {
	pool, err := New(count, timeout, func(ctx context.Context, j Job) error {
		err := process(ctx, db, j)
		if err != nil && !errors.Is(err, errSkipped) && !errors.Is(err, context.Canceled) {
			log.Warn("event processing failed", "event_id", j.EventID, "timeout", errors.Is(ctx.Err(), context.DeadlineExceeded))
		}
		return err
	})
	if err != nil {
		return err
	}
	var after int64
	const idle = 500 * time.Millisecond
	delay := idle
	for ctx.Err() == nil {
		batch, err := pending(ctx, db, after, 2*count)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			log.Warn("cannot poll events, check database and migrations", "retry_in", delay)
		} else {
			delay = idle
			if len(batch) > 0 {
				after = batch[len(batch)-1].EventID
				stats := pool.Run(ctx, batch)
				log.Info("event batch", "jobs", stats)
				continue
			}
			after = 0
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		if err != nil {
			delay = min(delay*2, 8*time.Second)
		}
	}
	return nil
}
