package obs

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"runtime"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdk "go.opentelemetry.io/otel/sdk/trace"
)

var (
	requests = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "hub_http_seconds", Help: "HTTP duration by registered route and status."}, []string{"route", "status"})
	Accepted = promauto.NewCounter(prometheus.CounterOpts{Name: "hub_accepted_total", Help: "Committed webhook events."})
	Active   = promauto.NewGauge(prometheus.GaugeOpts{Name: "hub_active_workers", Help: "Busy consumers."})
	Jobs     = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "hub_job_seconds", Help: "Consumer duration by outcome."}, []string{"outcome"})
	Delivery = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "hub_delivery_seconds", Help: "Destination request duration."}, []string{"result"})
)

type databaseMetrics struct {
	pool *pgxpool.Pool
	api  bool
}

func (databaseMetrics) Describe(chan<- *prometheus.Desc) {}
func (d databaseMetrics) Collect(ch chan<- prometheus.Metric) {
	emit := func(name string, v float64) {
		ch <- prometheus.MustNewConstMetric(prometheus.NewDesc("hub_"+name, name, nil, nil), prometheus.GaugeValue, v)
	}
	stat := d.pool.Stat()
	emit("db_acquired", float64(stat.AcquiredConns()))
	emit("db_capacity", float64(stat.MaxConns()))
	if !d.api {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var pending, processing, processed, failed, backlog, age, queuedAge, open float64
	err := d.pool.QueryRow(ctx, `SELECT
 count(*) FILTER(WHERE status='received' AND NOT coalesce(lease_until>now(),false)),
 count(*) FILTER(WHERE status='received' AND lease_until>now()),
 count(*) FILTER(WHERE status='processed'),count(*) FILTER(WHERE status='failed'),
 (SELECT count(*) FROM outbox_messages WHERE published_at IS NULL),
 (SELECT greatest(0,extract(epoch from now()-min(available_at))) FROM outbox_messages WHERE published_at IS NULL),
 (SELECT greatest(0,extract(epoch from now()-min(o.published_at))) FROM outbox_messages o
 JOIN events e ON e.id=o.event_id AND e.attempt=o.attempt
 WHERE e.status='received' AND o.published_at IS NOT NULL AND NOT coalesce(e.lease_until>now(),false)),
 (SELECT count(*) FROM destinations WHERE open_until>now()) FROM events`).Scan(&pending, &processing, &processed, &failed, &backlog, &age, &queuedAge, &open)
	if err != nil {
		emit("snapshot_up", 0)
		return
	}
	emit("snapshot_up", 1)
	emit("pending", pending)
	emit("processing", processing)
	emit("processed", processed)
	emit("failed", failed)
	emit("outbox", backlog)
	emit("outbox_due_age_seconds", age)
	emit("oldest_published_pending_seconds", queuedAge)
	emit("open_circuits", open)
}

func diagnostics(metrics http.Handler, profile bool) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics)
	if profile {
		mux.HandleFunc("GET /debug/pprof/", pprof.Index)
		mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	}
	return mux
}

const SchemaProbe = "SELECT events.correlation_id,events.traceparent,outbox_messages.available_at,destinations.open_until FROM integrations,events,delivery_attempts,outbox_messages,destinations LIMIT 0"

func Run(ctx context.Context, service string, pool *pgxpool.Pool, logger *slog.Logger, probes http.Handler) (func(), error) {
	slog.SetDefault(logger)
	addr := os.Getenv("METRICS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:9091"
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	opts := []sdk.TracerProviderOption{sdk.WithResource(resource.NewSchemaless(attribute.String("service.name", service)))}
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" {
		exporter, err := otlptracehttp.New(ctx)
		if err != nil {
			listener.Close()
			return nil, err
		}
		opts = append(opts, sdk.WithBatcher(exporter))
	}
	provider := sdk.NewTracerProvider(opts...)
	otel.SetTracerProvider(provider)
	registry := prometheus.NewRegistry()
	registry.MustRegister(databaseMetrics{pool, service == "api"})
	metrics := promhttp.HandlerFor(prometheus.Gatherers{registry, prometheus.DefaultGatherer}, promhttp.HandlerOpts{})
	profile := os.Getenv("ENABLE_PPROF") == "true" && listener.Addr().(*net.TCPAddr).IP.IsLoopback()
	if profile {
		runtime.SetMutexProfileFraction(10)
	}
	mux := http.NewServeMux()
	mux.Handle("/", diagnostics(metrics, profile))
	if probes != nil {
		mux.Handle("/health/", probes)
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("diagnostics stopped", "error", err)
		}
	}()
	return func() {
		server.Close()
		if profile {
			runtime.SetMutexProfileFraction(0)
		}
		stop, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := provider.Shutdown(stop); err != nil {
			logger.Warn("trace shutdown failed")
		}
	}, nil
}
