package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

func BenchmarkVerify(b *testing.B) {
	key := []byte("example-only-secret")
	for _, size := range []int{1024, 65536} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			raw := make([]byte, size)
			sig := signature(key, raw)
			b.SetBytes(int64(size))
			for b.Loop() {
				if !verify(key, raw, sig) {
					b.Fatal("verify")
				}
			}
		})
	}
}

func signature(key, raw []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write(raw)
	return fmt.Sprintf("sha256=%x", mac.Sum(nil))
}

func TestWebhookLoad(t *testing.T) {
	if os.Getenv("LOAD_TEST") != "1" {
		t.Skip("opt in with LOAD_TEST=1")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig("")
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("load_%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = 8
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	for _, name := range []string{"000001_initial", "000002_outbox", "000003_destinations", "000004_visibility"} {
		sql, err := os.ReadFile("../../migrations/" + name + ".up.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}
	prev := slog.Default()
	defer slog.SetDefault(prev)
	slog.SetDefault(slog.New(slog.NewJSONHandler(io.Discard, nil)))
	h, err := New(db, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	request(t, h, 201, "POST", "/v1/integrations", `{"name":"demo","provider":"test","webhook_secret":"1234567890123456"}`, "")
	server := httptest.NewServer(h)
	defer server.Close()
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 16}, Timeout: 10 * time.Second}
	defer client.CloseIdleConnections()
	const n = 8000
	samples := make([]time.Duration, n)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range 16 {
		wg.Go(func() {
			for j := i; j < n; j += 16 {
				then := time.Now()
				raw := fmt.Appendf(nil, `{"id":"evt%d","type":"push","data":{"value":"%s"}}`, j, bytes.Repeat([]byte("x"), 4096))
				req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/v1/webhooks/1", bytes.NewReader(raw))
				if err != nil {
					t.Error(err)
					return
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Signature", signature([]byte("1234567890123456"), raw))
				resp, err := client.Do(req)
				if err == nil {
					_, err = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
					if err == nil && resp.StatusCode == 201 {
						samples[j] = time.Since(then)
					}
				}
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	slices.Sort(samples)
	failures := 0
	for _, d := range samples {
		if d == 0 {
			failures++
		}
	}
	t.Logf("%s %s/%s procs=%d n=%d elapsed=%v req/s=%.1f errors=%d p50=%v p95=%v p99=%v pool wait=%v", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0), n, elapsed, n/elapsed.Seconds(), failures, samples[n/2], samples[n*95/100], samples[n*99/100], db.Stat().EmptyAcquireWaitTime())
	if failures != 0 {
		t.Fail()
	}
}
