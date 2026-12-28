package worker

import (
	"bytes"
	"context"
	"errors"
	"expvar"
	"fmt"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"integration-hub/internal/obs"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type reservation struct {
	httpStatus              int
	id, version, generation int64
	url                     string
	payload                 []byte
	state                   string
}

// Lock the event before the destination in both transactions. The separate
// count statement sees reservations committed while waiting for the row lock.
func (r *reservation) reserve(ctx context.Context, tx pgx.Tx, m message, timeout time.Duration) (string, error) {
	var valid, busy bool
	err := tx.QueryRow(ctx, `SELECT coalesce(destination_id,0),payload,
 coalesce(payload->>'id'=provider_event_id AND payload->>'type'=event_type
 AND jsonb_typeof(payload->'data')='object',false),
 coalesce(lease_until>clock_timestamp(),false)
 FROM events WHERE id=$1 AND attempt=$2 AND status='received' FOR UPDATE`, m.EventID, m.Attempt).Scan(&r.id, &r.payload, &valid, &busy)
	if errors.Is(err, pgx.ErrNoRows) {
		return "duplicate", nil
	}
	if err != nil {
		return "", err
	}
	if r.id == 0 || !valid {
		return process(ctx, tx, m)
	}
	var limit int
	var opened, cooling, limited bool
	err = tx.QueryRow(ctx, `SELECT url,max_inflight,generation,open_until IS NOT NULL,
 coalesce(open_until>clock_timestamp(),false),next_start>clock_timestamp()
 FROM destinations WHERE id=$1 FOR UPDATE`, r.id).Scan(&r.url, &limit, &r.generation, &opened, &cooling, &limited)
	if err != nil {
		return "", err
	}
	r.state = "closed"
	if opened {
		r.state = "open"
	}
	var active int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM events WHERE destination_id=$1 AND lease_until>clock_timestamp()`, r.id).Scan(&active); err != nil {
		return "", err
	}
	reason := ""
	switch {
	case busy:
		reason = "leased"
	case cooling:
		reason = "circuit_open"
	case limited:
		reason = "rate_limited"
	case active >= limit || opened && active > 0:
		reason = "saturated"
	}
	if reason != "" {
		// Re-arm the same attempt, even on redelivery after a worker crash.
		tag, err := tx.Exec(ctx, `UPDATE outbox_messages SET published_at=NULL,
 available_at=greatest(clock_timestamp()+interval '250 milliseconds',d.next_start,d.open_until)
 FROM destinations d WHERE d.id=$3 AND event_id=$1 AND attempt=$2`, m.EventID, m.Attempt, r.id)
		if err == nil && tag.RowsAffected() != 1 {
			return "", errors.New("missing outbox row")
		}
		return reason, err
	}
	if opened {
		r.state = "half_open"
	}
	_, err = tx.Exec(ctx, `UPDATE destinations SET next_start=clock_timestamp()+
 ceil(1000000.0/requests_per_second)::bigint*interval '1 microsecond' WHERE id=$1`, r.id)
	if err != nil {
		return "", err
	}
	err = tx.QueryRow(ctx, `UPDATE events SET lease_version=lease_version+1,
 lease_until=clock_timestamp()+($2::bigint+4000)*interval '1 millisecond'
 WHERE id=$1 RETURNING lease_version`, m.EventID, timeout.Milliseconds()).Scan(&r.version)
	if err == nil {
		_, err = tx.Exec(ctx, "INSERT INTO delivery_attempts(event_id,lease_version,attempt) VALUES($1,$2,$3)", m.EventID, r.version, m.Attempt)
	}
	return "send", err
}

var transient = errors.New("temporary destination failure")
var rejected = errors.New("destination rejected event")
var client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (r *reservation) post(ctx context.Context, m message) (cause error) {
	start := time.Now()
	ctx, span := obs.Start(ctx, obs.ID(ctx), "", "destination.post", trace.SpanKindClient)
	defer span.End()
	defer func() {
		result := "success"
		if cause != nil {
			result = "error"
			span.SetStatus(codes.Error, "delivery failed")
		}
		obs.Delivery.WithLabelValues(result).Observe(time.Since(start).Seconds())
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(r.payload))
	if err != nil || req.URL.User != nil || req.URL.Hostname() == "" {
		return rejected
	}
	req.Header.Set("Content-Type", "application/json")
	// Only the durable retry path should replay a POST on a broken connection.
	req.Header.Set(obs.Header, obs.ID(ctx))
	if parent := obs.Parent(ctx); parent != "" {
		req.Header.Set("traceparent", parent)
	}
	req.GetBody = nil
	req.Header.Set("Idempotency-Key", fmt.Sprintf("hub-%d-%d", r.id, m.EventID))
	resp, err := client.Do(req)
	if err != nil {
		return transient
	}
	r.httpStatus = resp.StatusCode
	span.SetAttributes(attribute.Int("http.response.status_code", r.httpStatus))
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500:
		return transient
	default:
		return rejected
	}
}

// A previous generation's slow response cannot close a newly opened circuit.
func (r *reservation) finish(ctx context.Context, tx pgx.Tx, m message, cause error) (string, error) {
	tag, err := tx.Exec(ctx, `UPDATE events SET lease_until=NULL WHERE id=$1 AND attempt=$2
 AND status='received' AND lease_version=$3 AND lease_until IS NOT NULL`, m.EventID, m.Attempt, r.version)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "duplicate", nil
	}
	err = tx.QueryRow(ctx, `UPDATE destinations SET
 failures=CASE WHEN $3 THEN failures+1 ELSE 0 END,
 open_until=CASE WHEN $3 AND (failures>=2 OR open_until IS NOT NULL)
 THEN clock_timestamp()+interval '10 seconds' END,
 generation=generation+CASE WHEN open_until IS NOT NULL OR ($3 AND failures>=2) THEN 1 ELSE 0 END
 WHERE id=$1 AND generation=$2
 RETURNING CASE WHEN open_until IS NULL THEN 'closed' ELSE 'open' END`, r.id, r.generation, cause == transient).Scan(&r.state)
	if errors.Is(err, pgx.ErrNoRows) {
		r.state = "superseded"
	} else if err != nil {
		return "", err
	}
	if cause != nil {
		return recordFailure(ctx, tx, m, cause)
	}
	return process(ctx, tx, m)
}

// Keys are bounded by the worker's decisions and states. Emit cumulative
// process counters in logs without exposing a new network listener.
var deliveryCounts = expvar.NewMap("delivery_total")

func countDecision(state, decision string) int64 {
	key := state + "." + decision
	deliveryCounts.Add(key, 1)
	return deliveryCounts.Get(key).(*expvar.Int).Value()
}

func dispatch(ctx context.Context, db database, log *slog.Logger, timeout time.Duration, m message) (string, error) {
	job, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var r reservation
	var outcome string
	err := pgx.BeginFunc(job, db, func(tx pgx.Tx) error {
		var err error
		outcome, err = r.reserve(job, tx, m, timeout)
		return err
	})
	if err != nil {
		return "", err
	}
	if r.state != "" {
		log.Info("destination admission", "destination_id", r.id, "event_id", m.EventID, "decision", outcome, "circuit", r.state, "delivery_total", countDecision(r.state, outcome))
	}
	if outcome != "send" {
		return outcome, nil
	}
	cause := r.post(job, m)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	recovery, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	err = pgx.BeginFunc(recovery, db, func(tx pgx.Tx) error {
		var err error
		outcome, err = r.finish(recovery, tx, m, cause)
		if err == nil {
			_, err = tx.Exec(recovery, `UPDATE delivery_attempts SET finished_at=clock_timestamp(),outcome=$3,http_status=nullif($4::integer,0) WHERE event_id=$1 AND lease_version=$2`, m.EventID, r.version, outcome, r.httpStatus)
		}
		return err
	})
	if err == nil {
		log.Info("destination result", "destination_id", r.id, "event_id", m.EventID, "circuit", r.state, "outcome", outcome, "http_status", r.httpStatus, "error", cause, "delivery_total", countDecision(r.state, outcome))
	}
	return outcome, err
}
