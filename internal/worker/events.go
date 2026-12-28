package worker

import (
	"context"
	"errors"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"integration-hub/internal/obs"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var errSkipped = errors.New("event already handled")

type database interface {
	Begin(context.Context) (pgx.Tx, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type message struct {
	EventID int64 `json:"event_id"`
	Attempt int   `json:"attempt"`
}

type publishFunc func(context.Context, message) error

// Hold one row lock until the broker confirms routing. A lost commit can
// produce a duplicate, but never hides an unconfirmed message.
func publishNext(ctx context.Context, db database, publish publishFunc) (bool, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var m message
	var id, parent string
	err = tx.QueryRow(ctx, `SELECT event_id,o.attempt,e.correlation_id,e.traceparent FROM outbox_messages o JOIN events e ON e.id=o.event_id
 WHERE published_at IS NULL AND available_at<=now()
 ORDER BY available_at,event_id LIMIT 1 FOR UPDATE OF o SKIP LOCKED`).Scan(&m.EventID, &m.Attempt, &id, &parent)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	ctx, span := obs.Start(ctx, id, parent, "outbox.publish", trace.SpanKindProducer)
	defer span.End()
	if err = publish(ctx, m); err != nil {
		span.SetStatus(codes.Error, "publish failed")
		return false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE outbox_messages SET published_at=clock_timestamp()
 WHERE event_id=$1 AND attempt=$2`, m.EventID, m.Attempt); err != nil {
		return false, err
	}
	err = tx.Commit(ctx)
	if err == nil {
		obs.Logger(ctx, slog.Default()).Info("published", "event_id", m.EventID, "attempt", m.Attempt)
	} else {
		span.SetStatus(codes.Error, "outbox commit failed")
	}
	return true, err
}

const maxAttempts = 5

func backoff(attempt int) time.Duration {
	ceiling := time.Second << (attempt - 1)
	return ceiling/2 + rand.N(ceiling/2)
}

func retryable(err error) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "40001", "40P01", "55P03", "57014", "53300", "57P01":
			return true
		}
	}
	return errors.Is(err, transient) || errors.Is(err, context.DeadlineExceeded) || pgconn.SafeToRetry(err) || pgconn.Timeout(err)
}

func process(ctx context.Context, db database, m message) (string, error) {
	var status string
	err := db.QueryRow(ctx, `WITH checked AS (
 SELECT id, (payload->>'id'=provider_event_id AND payload->>'type'=event_type
 AND jsonb_typeof(payload->'data')='object') AS valid FROM events WHERE id=$1)
 UPDATE events e SET status=CASE WHEN valid THEN 'processed' ELSE 'failed' END,
 dead_reason=CASE WHEN valid THEN NULL ELSE 'invalid stored event' END
 FROM checked WHERE e.id=checked.id AND e.status='received' AND e.attempt=$2 RETURNING e.status`, m.EventID, m.Attempt).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "duplicate", nil
	}
	return status, err
}

// Persist the decision with the parent context even when the job timed out.
// The guard also handles an ambiguous commit of the original update.
func recordFailure(ctx context.Context, db database, m message, cause error) (string, error) {
	var outcome string
	var err error
	if retryable(cause) && m.Attempt < maxAttempts {
		err = db.QueryRow(ctx, `WITH advanced AS (
 UPDATE events SET attempt=attempt+1 WHERE id=$1 AND attempt=$2 AND status='received'
 RETURNING id,attempt)
 INSERT INTO outbox_messages(event_id,attempt,available_at)
 SELECT id,attempt,now()+$3::bigint*interval '1 millisecond' FROM advanced
 RETURNING 'retry'`, m.EventID, m.Attempt, backoff(m.Attempt).Milliseconds()).Scan(&outcome)
	} else {
		reason := "permanent processing error"
		if retryable(cause) {
			reason = "retry limit reached"
		}
		err = db.QueryRow(ctx, `UPDATE events SET status='failed',dead_reason=$3
 WHERE id=$1 AND attempt=$2 AND status='received' RETURNING status`, m.EventID, m.Attempt, reason).Scan(&outcome)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "duplicate", nil
	}
	return outcome, err
}
