package worker

import (
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestPostgresTransitions(t *testing.T) {
	if os.Getenv("TEST_POSTGRES") != "1" {
		t.Skip("set TEST_POSTGRES=1")
	}
	ctx := t.Context()
	db, err := pgx.Connect(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	_, err = db.Exec(ctx, `CREATE TEMP TABLE events(id bigint primary key,provider_event_id text,event_type text,payload jsonb,status text);
 INSERT INTO events VALUES (1,'x','push','{"id":"x","type":"push","data":{}}','received'),(2,'y','push','{}','received')`)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := pending(ctx, db, 0, 2)
	if err != nil || len(jobs) != 2 {
		t.Fatal(jobs, err)
	}
	if err = process(ctx, db, jobs[0]); err != nil {
		t.Fatal(err)
	}
	if err = process(ctx, db, jobs[0]); !errors.Is(err, errSkipped) {
		t.Fatal(err)
	}
	if err = process(ctx, db, jobs[1]); err == nil {
		t.Fatal("accepted invalid envelope")
	}
	var states []string
	if err = db.QueryRow(ctx, "SELECT array_agg(status ORDER BY id) FROM events").Scan(&states); err != nil || len(states) != 2 || states[0] != "processed" || states[1] != "failed" {
		t.Fatal(states, err)
	}
	if jobs, err = pending(ctx, db, 0, 2); err != nil || len(jobs) != 0 {
		t.Fatal(jobs, err)
	}
}
