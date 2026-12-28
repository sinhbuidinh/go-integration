package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"integration-hub/internal/obs"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type DB interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

type server struct {
	db  DB
	box cipher.AEAD
}

func New(db DB, key []byte) (http.Handler, error) {
	if len(key) != 32 {
		return nil, errors.New("WEBHOOK_KEY must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	s := server{db, box}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", live)
	mux.HandleFunc("GET /health/live", live)
	mux.HandleFunc("GET /health/ready", s.ready)
	mux.HandleFunc("GET /v1/integrations", s.listIntegrations)
	mux.HandleFunc("POST /v1/integrations", s.save)
	mux.HandleFunc("GET /v1/integrations/{id}", s.getIntegration)
	mux.HandleFunc("PUT /v1/integrations/{id}", s.save)
	mux.HandleFunc("DELETE /v1/integrations/{id}", s.remove)
	mux.HandleFunc("POST /v1/webhooks/{id}", s.receive)
	mux.HandleFunc("GET /v1/events", s.listEvents)
	mux.HandleFunc("GET /v1/events/{id}", s.getEvent)
	return obs.HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		if pattern == "" {
			// Preserve the standard mux's method discovery for JSON errors.
			probe := &routeError{ResponseWriter: w}
			mux.ServeHTTP(probe, r)
			return
		}
		mux.ServeHTTP(w, r)
	})), nil
}

type routeError struct{ http.ResponseWriter }

func (w *routeError) WriteHeader(code int) { fail(w.ResponseWriter, code, http.StatusText(code)) }

func (w *routeError) Write(p []byte) (int, error) { return len(p), nil }

func respond(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	respond(w, code, map[string]string{"error": msg})
}

func dbError(w http.ResponseWriter, err error) {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, 404, "not found")
	case errors.As(err, &pg) && pg.Code == "23505":
		fail(w, 409, "duplicate event")
	case pg != nil && pg.Code == "23503":
		fail(w, 409, "integration has events")
	case pg != nil && strings.HasPrefix(pg.Code, "22"):
		fail(w, 400, "invalid data")
	default:
		fail(w, 503, "service unavailable")
	}
}

func live(w http.ResponseWriter, _ *http.Request) { respond(w, 200, map[string]string{"status": "ok"}) }

func (s server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if _, err := s.db.Exec(ctx, "SELECT events.correlation_id, events.traceparent FROM integrations, events, delivery_attempts LIMIT 0"); err != nil {
		fail(w, 503, "not ready")
		return
	}
	live(w, r)
}

func id(w http.ResponseWriter, r *http.Request) (int64, bool) {
	n, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || n <= 0 {
		fail(w, 400, "invalid id")
		return 0, false
	}
	return n, true
}

func body(w http.ResponseWriter, r *http.Request) []byte {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		fail(w, 415, "expected application/json")
		return nil
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		fail(w, 413, "body too large")
		return nil
	}
	if err != nil || !utf8.Valid(raw) || !json.Valid(raw) {
		fail(w, 400, "invalid JSON")
		return nil
	}
	return raw
}

func valid(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 200 && !strings.ContainsRune(s, 0)
}
