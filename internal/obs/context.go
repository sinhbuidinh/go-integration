package obs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const Header = "X-Correlation-ID"

type key struct{}

var valid = regexp.MustCompile("^[a-zA-Z0-9._-]{1,96}$")

func ID(ctx context.Context) string { id, _ := ctx.Value(key{}).(string); return id }
func Parent(ctx context.Context) string {
	c := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, c)
	return c["traceparent"]
}
func Start(ctx context.Context, id, parent, name string, kind trace.SpanKind) (context.Context, trace.Span) {
	if !valid.MatchString(id) {
		var b [16]byte
		rand.Read(b[:])
		id = hex.EncodeToString(b[:])
	}
	if parent != "" {
		ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": parent})
	}
	return otel.Tracer("hub").Start(context.WithValue(ctx, key{}, id), name, trace.WithSpanKind(kind), trace.WithAttributes(attribute.String("correlation_id", id)))
}
func Logger(ctx context.Context, l *slog.Logger) *slog.Logger {
	return l.With("correlation_id", ID(ctx), "trace_id", trace.SpanContextFromContext(ctx).TraceID().String())
}

type response struct {
	http.ResponseWriter
	code int
}

func (w *response) WriteHeader(code int) { w.code = code; w.ResponseWriter.WriteHeader(code) }

func HTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ctx, span := Start(r.Context(), r.Header.Get(Header), r.Header.Get("traceparent"), "HTTP", trace.SpanKindServer)
		defer span.End()
		w.Header().Set(Header, ID(ctx))
		out := &response{w, 200}
		r = r.WithContext(ctx)
		next.ServeHTTP(out, r)
		route := r.Pattern
		// Only registered application patterns are safe metric dimensions.
		if route == "" {
			route = "unmatched"
		}
		span.SetName(route)
		span.SetAttributes(attribute.Int("http.response.status_code", out.code))
		if out.code >= 500 {
			span.SetStatus(codes.Error, "HTTP failure")
		}
		elapsed := time.Since(start)
		requests.WithLabelValues(route, strconv.Itoa(out.code)).Observe(elapsed.Seconds())
		Logger(ctx, slog.Default()).Info("request", "route", route, "status", out.code, "duration_ms", elapsed.Milliseconds())
	})
}
