package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func request(t *testing.T, h http.Handler, code int, method, path, body, sig string) string {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if sig != "" {
		r.Header.Set("X-Signature", sig)
	}
	r.Header.Set("X-Correlation-ID", "test-correlation")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != code || code != 204 && !json.Valid(w.Body.Bytes()) {
		t.Fatalf("%s %s got %d want %d, body %s", method, path, w.Code, code, w.Body)
	}
	return w.Body.String()
}

func TestValidation(t *testing.T) {
	h, err := New(nil, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"{}", "null", "{}{}", "{", `{"name":"x","extra":1}`} {
		request(t, h, 400, "POST", "/v1/integrations", bad, "")
		request(t, h, 400, "POST", "/v1/webhooks/1", bad, "")
	}
	request(t, h, 415, "POST", "/v1/integrations", "", "")
	request(t, h, 413, "POST", "/v1/webhooks/1", strings.Repeat("a", 1<<20+1), "")
	for _, q := range []string{"limit=101", "offset=-1", "integration_id=x", "limit=1&limit=2"} {
		request(t, h, 400, "GET", "/v1/events?"+q, "", "")
	}
}

func TestVerify(t *testing.T) {
	sig := "sha256=f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8"
	msg := []byte("The quick brown fox jumps over the lazy dog")
	if !verify([]byte("key"), msg, sig) || verify([]byte("key"), append(msg, ' '), sig) {
		t.Fatal("signature mismatch")
	}
}

func TestPostgres(t *testing.T) {
	if os.Getenv("TEST_POSTGRES") != "1" {
		t.Skip("set TEST_POSTGRES=1 for PostgreSQL")
	}
	ctx := t.Context()
	db, err := pgx.Connect(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	// Private temporary tables keep tests independent from development data.
	for _, file := range []string{"000001_initial.up.sql", "000002_outbox.up.sql", "000003_destinations.up.sql", "000004_visibility.up.sql"} {
		sql, err := os.ReadFile("../../migrations/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(ctx, strings.ReplaceAll(string(sql), "CREATE TABLE", "CREATE TEMP TABLE")); err != nil {
			t.Fatal(err)
		}
	}
	h, err := New(db, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	call := func(code int, m, p, b, s string) string { t.Helper(); return request(t, h, code, m, p, b, s) }
	call(200, "GET", "/health/ready", "", "")
	const input = `{"name":"demo","provider":"test","webhook_secret":"1234567890123456"}`
	const path = "/v1/integrations"
	const hook = "/v1/webhooks/1"
	if strings.Contains(call(201, "POST", path, input, ""), "123456") {
		t.Fatal("secret exposed")
	}
	call(200, "GET", path, "", "")
	call(200, "GET", path+"/1", "", "")
	call(200, "PUT", path+"/1", strings.Replace(input, "{", `{"status":"disabled",`, 1), "")
	const raw = `{"id":"evt1","type":"push","data":{"x":1}}`
	mac := hmac.New(sha256.New, []byte("1234567890123456"))
	mac.Write([]byte(raw))
	sig := fmt.Sprintf("sha256=%x", mac.Sum(nil))
	call(404, "POST", hook, raw, sig)
	call(200, "PUT", path+"/1", input, "")
	call(401, "POST", hook, raw, "")
	call(401, "POST", hook, raw+" ", sig)
	if _, err := db.Exec(ctx, "INSERT INTO destinations(url) VALUES('https://example.invalid'); UPDATE integrations SET destination_id=1"); err != nil {
		t.Fatal(err)
	}
	call(201, "POST", hook, raw, sig)
	if _, err := db.Exec(ctx, "UPDATE integrations SET destination_id=NULL"); err != nil {
		t.Fatal(err)
	}
	var destination int64
	if err := db.QueryRow(ctx, "SELECT destination_id FROM events WHERE id=1").Scan(&destination); err != nil || destination != 1 {
		t.Fatal(destination, err)
	}
	call(409, "POST", hook, raw, sig)
	var queued int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM outbox_messages WHERE event_id=1").Scan(&queued); err != nil || queued != 1 {
		t.Fatal(queued, err)
	}
	call(409, "DELETE", path+"/1", "", "")
	detail := call(200, "GET", "/v1/events/1", "", "")
	if !strings.Contains(detail, `"correlation_id":"test-correlation"`) || !strings.Contains(detail, `"delivery_attempts":[]`) {
		t.Fatal(detail)
	}
	if !strings.Contains(detail, "payload") {
		t.Fatal("missing payload")
	}
	if !strings.Contains(call(200, "GET", "/v1/events?limit=1&integration_id=1&event_type=push&status=received", "", ""), "evt1") {
		t.Fatal("missing event")
	}
	for _, q := range []string{"offset=1", "event_type=other", "integration_id=2"} {
		if strings.TrimSpace(call(200, "GET", "/v1/events?"+q, "", "")) != "[]" {
			t.Fatal(q)
		}
	}
	call(201, "POST", path, input, "")
	call(204, "DELETE", path+"/2", "", "")
	call(404, "GET", path+"/2", "", "")
	if _, err := db.Exec(ctx, "ALTER TABLE outbox_messages ADD CHECK (event_id=1)"); err != nil {
		t.Fatal(err)
	}
	second := strings.Replace(raw, "evt1", "evt2", 1)
	mac.Reset()
	mac.Write([]byte(second))
	call(503, "POST", hook, second, fmt.Sprintf("sha256=%x", mac.Sum(nil)))
	if err := db.QueryRow(ctx, "SELECT count(*) FROM events").Scan(&queued); err != nil || queued != 1 {
		t.Fatal("event survived failed outbox insert", queued, err)
	}
	db.Close(ctx)
	call(503, "GET", "/health/ready", "", "")
	call(200, "GET", "/health/live", "", "")
	if strings.Contains(call(503, "GET", path, "", ""), "closed") {
		t.Fatal("database error leaked")
	}
}
