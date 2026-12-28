package worker

import (
	"net/http/httptest"
	"testing"
)

func TestDisconnectedProbes(t *testing.T) {
	var h Health
	handler := h.Probes(t.Context(), nil)
	for path, want := range map[string]int{"startup": 200, "live": 200, "ready": 503} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/health/"+path, nil))
		if w.Code != want {
			t.Errorf("%s = %d, want %d", path, w.Code, want)
		}
	}
}
