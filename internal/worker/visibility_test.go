package worker

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"integration-hub/internal/api"
)

func TestWebhookTrace(t *testing.T) {
	url := os.Getenv("TEST_AMQP_URL")
	if url == "" || os.Getenv("TEST_POSTGRES") != "1" {
		t.Skip("requires isolated broker and PostgreSQL")
	}
	uri, err := amqp.ParseURI(url)
	if err != nil || uri.Vhost != "phase3_test" {
		t.Fatal("requires phase3_test")
	}
	ctx := t.Context()
	db, err := pgx.Connect(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	for _, name := range []string{"000001_initial", "000002_outbox", "000003_destinations", "000004_visibility"} {
		sql, err := os.ReadFile("../../migrations/" + name + ".up.sql")
		if err != nil {
			t.Fatal(err)
		}
		execute(t, db, strings.ReplaceAll(string(sql), "CREATE TABLE", "CREATE TEMP TABLE"))
	}
	prev := otel.GetTracerProvider()
	provider := sdk.NewTracerProvider()
	otel.SetTracerProvider(provider)
	defer otel.SetTracerProvider(prev)
	defer provider.Shutdown(ctx)
	h, err := api.New(db, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	const parent = "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"
	call := func(method, path, body string, status int) string {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Correlation-ID", "visibility-test")
		r.Header.Set("traceparent", parent)
		mac := hmac.New(sha256.New, []byte("1234567890123456"))
		mac.Write([]byte(body))
		r.Header.Set("X-Signature", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	call("POST", "/v1/integrations", `{"name":"demo","provider":"test","webhook_secret":"1234567890123456"}`, 201)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Correlation-ID") != "visibility-test" || !strings.HasPrefix(r.Header.Get("traceparent"), parent[:36]) {
			t.Error("lost context")
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	execute(t, db, "INSERT INTO destinations(url) VALUES($1)", server.URL)
	execute(t, db, "UPDATE integrations SET destination_id=1")
	call("POST", "/v1/webhooks/1", `{"id":"one","type":"test","data":{}}`, 201)
	err = session(ctx, url, func(ctx context.Context, ch *amqp.Channel) error {
		send, err := publisher(ch)
		if err != nil {
			return err
		}
		if sent, err := publishNext(ctx, db, send); err != nil || !sent {
			return fmt.Errorf("publish: %v", err)
		}
		d, ok, err := ch.Get(queue, false)
		if err != nil || !ok {
			return fmt.Errorf("delivery: %v", err)
		}
		return handle(ctx, db, slog.Default(), time.Second, d)
	})
	if err != nil {
		t.Fatal(err)
	}
	detail := call("GET", "/v1/events/1", "", 200)
	if !strings.Contains(detail, `"http_status":204`) || !strings.Contains(detail, `"outcome":"processed"`) {
		t.Fatal(detail)
	}
}
