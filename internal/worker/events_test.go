package worker

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	amqp "github.com/rabbitmq/amqp091-go"
)

func testDB(t *testing.T) *pgx.Conn {
	t.Helper()
	if os.Getenv("TEST_POSTGRES") != "1" {
		t.Skip("set TEST_POSTGRES=1")
	}
	ctx := t.Context()
	db, err := pgx.Connect(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	_, err = db.Exec(ctx, `CREATE TEMP TABLE integrations(id bigint primary key); CREATE TEMP TABLE events(id bigint primary key,provider_event_id text,event_type text,payload jsonb,status text);
 INSERT INTO events VALUES (1,'x','push','{"id":"x","type":"push","data":{}}','received'),(2,'y','push','{}','received')`)
	if err != nil {
		t.Fatal(err)
	}
	sql, err := os.ReadFile("../../migrations/000002_outbox.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, strings.ReplaceAll(string(sql), "CREATE TABLE", "CREATE TEMP TABLE")); err != nil {
		t.Fatal(err)
	}
	sql, err = os.ReadFile("../../migrations/000003_destinations.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, strings.ReplaceAll(string(sql), "CREATE TABLE", "CREATE TEMP TABLE")); err != nil {
		t.Fatal(err)
	}
	sql, err = os.ReadFile("../../migrations/000004_visibility.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, strings.ReplaceAll(string(sql), "CREATE TABLE", "CREATE TEMP TABLE")); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCrashRecovery(t *testing.T) {
	db := testDB(t)
	ctx := t.Context()
	outage := errors.New("broker offline")
	if sent, err := publishNext(ctx, db, func(context.Context, message) error { return outage }); sent || !errors.Is(err, outage) {
		t.Fatal(sent, err)
	}
	var deliveries []message
	send := func(_ context.Context, m message) error { deliveries = append(deliveries, m); return nil }
	// Simulate a database failure after the broker accepted the message.
	if _, err := db.Exec(ctx, "ALTER TABLE outbox_messages ADD CONSTRAINT crash CHECK(published_at IS NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := publishNext(ctx, db, send); err == nil {
		t.Fatal("expected mark failure")
	}
	if _, err := db.Exec(ctx, "ALTER TABLE outbox_messages DROP CONSTRAINT crash"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if sent, err := publishNext(ctx, db, send); !sent || err != nil {
			t.Fatal(sent, err)
		}
	}
	if sent, err := publishNext(ctx, db, send); sent || err != nil {
		t.Fatal(sent, err)
	}
	if len(deliveries) != 3 || deliveries[0] != deliveries[1] {
		t.Fatal(deliveries)
	}
	for i, want := range []string{"processed", "duplicate", "failed"} {
		if got, err := process(ctx, db, deliveries[i]); got != want || err != nil {
			t.Fatal(got, err)
		}
	}
}

func TestRetryPolicy(t *testing.T) {
	if retryable(errors.New("invalid")) || !retryable(&pgconn.PgError{Code: "40001"}) {
		t.Fatal("classification")
	}
	for attempt := 1; attempt < maxAttempts; attempt++ {
		cap := time.Second << (attempt - 1)
		if d := backoff(attempt); d < cap/2 || d >= cap {
			t.Fatal(d)
		}
	}
}

func TestRetryExhaustion(t *testing.T) {
	db := testDB(t)
	ctx := t.Context()
	for i := 1; i <= maxAttempts; i++ {
		m := message{1, i}
		want := "retry"
		if i == maxAttempts {
			want = "failed"
		}
		if got, err := recordFailure(ctx, db, m, context.DeadlineExceeded); got != want || err != nil {
			t.Fatal(got, err)
		}
		if got, err := process(ctx, db, m); got != "duplicate" || err != nil {
			t.Fatal(got, err)
		}
	}
	var reason string
	var retries int
	if err := db.QueryRow(ctx, `SELECT dead_reason,(SELECT count(*) FROM outbox_messages WHERE event_id=1 AND available_at>now()) FROM events WHERE id=1`).Scan(&reason, &retries); err != nil || reason != "retry limit reached" || retries != 4 {
		t.Fatal(reason, retries, err)
	}
}

func TestBrokerRestartDelivery(t *testing.T) {
	url := os.Getenv("TEST_AMQP_URL")
	if url == "" {
		t.Skip("requires dedicated empty TEST_AMQP_URL vhost")
	}
	uri, err := amqp.ParseURI(url)
	if err != nil || uri.Vhost != "phase3_test" {
		t.Fatal("broker test requires the isolated phase3_test vhost")
	}
	db := testDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err = session(ctx, url, func(ctx context.Context, ch *amqp.Channel) error {
		send, err := publisher(ch)
		if err != nil {
			return err
		}
		if err := ch.QueueUnbind(queue, route, exchange, nil); err != nil {
			return err
		}
		if sent, err := publishNext(ctx, db, send); sent || err == nil {
			return errors.New("unroutable message marked published")
		}
		if err := topology(ch); err != nil {
			return err
		}
		if sent, err := publishNext(ctx, db, send); err != nil || !sent {
			return errors.New("publish failed")
		}
		d, ok, err := ch.Get(queue, false)
		if err != nil || !ok || d.DeliveryMode != amqp.Persistent || d.CorrelationId == "" {
			return errors.New("missing persistent delivery")
		}
		// Commit, then lose the consumer connection without acknowledging.
		_, err = process(ctx, db, message{1, 1})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	err = session(ctx, url, func(ctx context.Context, ch *amqp.Channel) error {
		deliveries, err := ch.Consume(queue, "", false, false, false, false, nil)
		if err != nil {
			return err
		}
		select {
		case d := <-deliveries:
			if !d.Redelivered {
				return errors.New("expected redelivery")
			}
			return handle(ctx, db, slog.Default(), time.Second, d)
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}
