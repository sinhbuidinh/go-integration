package obs

import (
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPropagation(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdk.NewTracerProvider(sdk.WithSpanProcessor(recorder))
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	defer otel.SetTracerProvider(old)
	defer provider.Shutdown(t.Context())
	mux := http.NewServeMux()
	mux.HandleFunc("GET /events/{id}", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		for _, kind := range []trace.SpanKind{trace.SpanKindProducer, trace.SpanKindConsumer, trace.SpanKindClient} {
			var span trace.Span
			ctx, span = Start(t.Context(), ID(ctx), Parent(ctx), "next", kind)
			span.End()
		}
		if ID(ctx) != "demo-5" {
			t.Fatal(ID(ctx))
		}
	})
	r := httptest.NewRequest("GET", "/events/private-id", nil)
	r.Header.Set(Header, "demo-5")
	w := httptest.NewRecorder()
	HTTP(mux).ServeHTTP(w, r)
	spans := recorder.Started()
	if len(spans) != 4 || w.Header().Get(Header) != "demo-5" {
		t.Fatal(len(spans), w.Header())
	}
	for i := 1; i < len(spans); i++ {
		if spans[i].Parent().SpanID() != spans[i-1].SpanContext().SpanID() || spans[i].SpanContext().TraceID() != spans[0].SpanContext().TraceID() {
			t.Fatal("broken parent")
		}
	}
	w = httptest.NewRecorder()
	diagnostics(promhttp.Handler(), false).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), "GET /events/{id}") || strings.Contains(w.Body.String(), "private-id") {
		t.Error("route label")
	}
}

func TestDiagnostics(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		w := httptest.NewRecorder()
		diagnostics(http.NotFoundHandler(), enabled).ServeHTTP(w, httptest.NewRequest("GET", "/debug/pprof/", nil))
		if (w.Code == 200) != enabled {
			t.Fatal(w.Code)
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set(Header, "invalid value")
	HTTP(http.NotFoundHandler()).ServeHTTP(w, r)
	if !valid.MatchString(w.Header().Get(Header)) {
		t.Fatal("invalid correlation fallback")
	}
}
