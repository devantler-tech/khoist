package httpsource

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// A parseable prefix is still incomplete, even when the source reports 200.
func TestExportFaultsAndRecovery(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, result  string
		status        int
		header, value string
	}{
		{"revoked", "upstream_error", http.StatusUnauthorized, "", ""},
		{"source full", "upstream_error", http.StatusInsufficientStorage, "", ""},
		{"partial", "invalid_response", http.StatusOK, "Content-Range", "bytes 0-3/90"},
		{"cut", "upstream_error", http.StatusOK, "Content-Length", "90"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			upstream := httptest.NewTLSServer(
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if n := calls.Add(1); n == 2 || n == 3 {
						if tc.header != "" {
							w.Header().Set(tc.header, tc.value)
						}
						w.WriteHeader(tc.status)
						_, _ = io.WriteString(w, "1234")
						return
					}
					_, _ = io.WriteString(w, "[1234,5678]")
				}),
			)
			defer upstream.Close()
			service, _ := fixture(t, upstream)
			for i, step := range []struct {
				path   string
				status int
				body   string
				ready  float64
			}{
				{"/readyz", 200, "{\"ready\":true,\"reason\":\"SourceReady\"}", 1},
				{"/api/data", 502, "SourceUnavailable\n", 0},
				{"/readyz", 503, "{\"ready\":false,\"reason\":\"SourceUnavailable\"}", 0},
				{"/readyz", 200, "{\"ready\":true,\"reason\":\"SourceReady\"}", 1},
				{"/api/data", 200, "[1234,5678]", 1},
			} {
				handler := service.ManagementHandler()
				if step.path == "/api/data" {
					handler = service.PublicHandler()
				}
				got := request(handler, http.MethodGet, step.path, "")
				if got.Code != step.status || got.Body.String() != step.body {
					t.Errorf("step %d: unexpected response on %s (%d)", i, step.path, got.Code)
				}
				management := service.ManagementHandler()
				ready, stamp := publicHealthSample(t, management)
				if ready != step.ready || stamp <= 0 {
					t.Errorf("step %d: readiness=%v, timestamp=%v", i, ready, stamp)
				}
				if request(management, http.MethodGet, "/healthz", "").Code != 200 ||
					int(calls.Load()) != i+1 {
					t.Fatal("probe or scrape repeated a source read")
				}
			}
			metrics := request(
				service.ManagementHandler(),
				http.MethodGet,
				"/metrics",
				"",
			).Body.String()
			for _, operation := range []string{"query", "probe"} {
				want := fmt.Sprintf(
					"http_source_requests_total{operation=%q,result=%q} 1\n",
					operation,
					tc.result,
				)
				if !strings.Contains(metrics, want) || strings.Contains(metrics, upstream.URL) {
					t.Errorf("expected a safe %s counter for %s", tc.result, operation)
				}
			}
		})
	}
}
