package contractprobe

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Returning a range with status 200 must not establish contract reachability.
func TestRangeDoesNotProveReachability(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 2 {
			w.Header().Set("Content-Range", "bytes 0-6/45")
		}
		_, _ = io.WriteString(w, "private")
	}))
	defer server.Close()
	service := trustedService(t, server)
	for i, step := range []struct {
		status        int
		reason, ready string
	}{
		{200, "ContractReachable", "1"},
		{503, "ContractInvalidResponse\n", "0"},
		{200, "ContractReachable", "1"},
	} {
		got := request(t, service, http.MethodGet, "/readyz")
		metrics := request(t, service, http.MethodGet, "/metrics").Body.String()
		if got.Code != step.status || got.Body.String() != step.reason ||
			!strings.Contains(metrics, "contract_probe_ready "+step.ready+"\n") {
			t.Errorf(
				"step %d: probe returned %d, want %d and ready %s",
				i,
				got.Code,
				step.status,
				step.ready,
			)
		}
		if strings.Contains(metrics, server.URL) || strings.Contains(metrics, "private") ||
			request(t, service, http.MethodGet, "/healthz").Code != 200 ||
			int(calls.Load()) != i+1 {
			t.Fatal("unsafe metrics, repeated read or failed liveness")
		}
	}
}
