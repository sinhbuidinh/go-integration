package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"integration-hub/internal/api"
)

func TestRoutes(t *testing.T) {
	for _, tc := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/healthz", http.StatusOK},
		{http.MethodHead, "/healthz", http.StatusOK},
		{http.MethodPost, "/healthz", http.StatusMethodNotAllowed},
		{http.MethodGet, "/missing", http.StatusNotFound},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler, err := api.New(nil, make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			handler.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
			if response.Code != tc.status {
				t.Fatalf("status = %d; want %d", response.Code, tc.status)
			}
			if tc.method == http.MethodGet && tc.status == http.StatusOK {
				if got := response.Header().Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q; want application/json", got)
				}
				if got := response.Body.String(); got != "{\"status\":\"ok\"}\n" {
					t.Errorf("body = %q; want health JSON", got)
				}
			}
		})
	}
}
