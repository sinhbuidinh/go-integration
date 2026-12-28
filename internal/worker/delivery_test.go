package worker

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func execute(t *testing.T, db *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := db.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestCircuit(t *testing.T) {
	db := testDB(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") != "hub-1-1" {
			t.Error("key changed")
		}
		if calls.Add(1) <= 4 {
			w.WriteHeader(503)
		}
	}))
	defer server.Close()
	execute(t, db, "INSERT INTO destinations(url) VALUES($1)", server.URL)
	execute(t, db, "UPDATE events SET destination_id=1")
	for i, want := range []string{"retry", "retry", "retry", "circuit_open", "retry", "circuit_open", "processed", "duplicate"} {
		attempt := []int{1, 2, 3, 4, 4, 5, 5, 5}[i]
		execute(t, db, "UPDATE destinations SET next_start='-infinity'")
		if i == 4 || i == 6 {
			execute(t, db, "UPDATE destinations SET open_until=now()")
		}
		got, err := dispatch(t.Context(), db, slog.Default(), time.Second, message{1, attempt})
		if err != nil || got != want {
			t.Fatalf("step %d got %s %v", i, got, err)
		}
	}
	var attempts int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM delivery_attempts WHERE finished_at IS NOT NULL AND ((http_status=503 AND outcome='retry') OR (http_status=200 AND outcome='processed'))").Scan(&attempts); err != nil || attempts != 5 {
		t.Fatal(attempts, err)
	}
	var closed bool
	if err := db.QueryRow(t.Context(), "SELECT open_until IS NULL AND failures=0 FROM destinations").Scan(&closed); err != nil || !closed || calls.Load() != 5 {
		t.Fatal(closed, calls.Load(), err)
	}
}

func TestConcurrentWorkers(t *testing.T) {
	if os.Getenv("TEST_POSTGRES") != "1" {
		t.Skip("set TEST_POSTGRES=1")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	schema := fmt.Sprintf("worker_test_%d", time.Now().UnixNano())
	connect := func() *pgx.Conn {
		db, err := pgx.Connect(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close(context.Background()) })
		return db
	}
	a, b := connect(), connect()
	execute(t, a, "CREATE SCHEMA "+schema)
	defer execute(t, a, "DROP SCHEMA "+schema+" CASCADE")
	for _, db := range []*pgx.Conn{a, b} {
		execute(t, db, "SET search_path TO "+schema)
	}
	for _, name := range []string{"000001_initial", "000002_outbox", "000003_destinations", "000004_visibility"} {
		sql, err := os.ReadFile("../../migrations/" + name + ".up.sql")
		if err != nil {
			t.Fatal(err)
		}
		execute(t, a, string(sql))
	}
	entered, release := make(chan struct{}, 2), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
	}))
	defer server.Close()
	defer cancel()
	execute(t, a, "INSERT INTO destinations(url,requests_per_second,max_inflight) VALUES($1,1,1)", server.URL)
	execute(t, a, `INSERT INTO integrations(name,provider,webhook_secret,status) VALUES('a','b','x','active');
 INSERT INTO events(integration_id,destination_id,provider_event_id,event_type,payload)
 SELECT 1,1,i::text,'push',jsonb_build_object('id',i::text,'type','push','data','{}'::jsonb) FROM generate_series(1,2) i;
 INSERT INTO outbox_messages(event_id,published_at) SELECT id,now() FROM events`)
	run := func(db *pgx.Conn, id int64) string {
		got, err := dispatch(ctx, db, slog.Default(), 5*time.Second, message{id, 1})
		if err != nil {
			return err.Error()
		}
		return got
	}
	done := make(chan string, 1)
	go func() { done <- run(a, 1) }()
	select {
	case <-entered:
	case result := <-done:
		t.Fatal(result)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if got := run(b, 2); got != "rate_limited" {
		t.Fatal(got)
	}
	execute(t, b, "UPDATE destinations SET next_start=now()")
	if got := run(b, 2); got != "saturated" {
		t.Fatal(got)
	}
	if got := run(b, 1); got != "leased" {
		t.Fatal(got)
	}
	close(release)
	if got := <-done; got != "processed" {
		t.Fatal(got)
	}
	if got := run(b, 2); got != "processed" {
		t.Fatal(got)
	}
}

func TestDestinationTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(50 * time.Millisecond) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := (&reservation{url: server.URL}).post(ctx, message{1, 1}); !retryable(err) {
		t.Fatal(err)
	}
}

func TestLeaseRecovery(t *testing.T) {
	db := testDB(t)
	ctx := t.Context()
	execute(t, db, "INSERT INTO destinations(url) VALUES('https://example.invalid'); UPDATE events SET destination_id=1")
	m := message{1, 1}
	var old, current reservation
	for _, r := range []*reservation{&old, &current} {
		execute(t, db, "UPDATE events SET lease_until=now(); UPDATE destinations SET next_start=now()")
		if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			got, err := r.reserve(ctx, tx, m, time.Second)
			if got != "send" {
				return fmt.Errorf("reserve %s %v", got, err)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		got, err := old.finish(ctx, tx, m, transient)
		if got != "duplicate" {
			return fmt.Errorf("stale result %s %v", got, err)
		}
		got, err = current.finish(ctx, tx, m, nil)
		if got != "processed" {
			return fmt.Errorf("current result %s %v", got, err)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := dispatch(ctx, db, slog.Default(), time.Second, m); err == nil {
		t.Fatal("database outage must prevent acknowledgement")
	}
}
