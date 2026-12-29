package composedproduct

import (
	"bytes"
	"encoding/pem"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Exercise both published inputs. An HTTP success code alone does not establish
// that the producer returned one complete and unambiguous representation.
func TestProducerResponseRecovery(t *testing.T) {
	for _, input := range []string{"rows", "export"} {
		for _, fault := range []struct{ name, header, value string }{
			{"partial", "Content-Range", "bytes 0-3/90"},
			{"truncated", "Content-Length", "90"},
			{"conflicting media types", "Content-Type", "text/html"},
		} {
			t.Run(input+"/"+fault.name, func(t *testing.T) {
				var failed atomic.Bool
				var calls atomic.Int32
				upstream := httptest.NewUnstartedServer(
					http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Content-Type", "application/json")
						if r.URL.Path == "/"+input {
							calls.Add(1)
							if failed.Load() {
								w.Header().Add(fault.header, fault.value)
							}
						}
						body := goodRows
						if r.URL.Path == "/export" {
							body = goodExport
						}
						_, _ = io.WriteString(w, body)
					}),
				)
				// Cancelling the other read can make this server log a TLS failure.
				// Keep its logs separate from the product's diagnostic under test.
				upstream.Config.ErrorLog = log.New(io.Discard, "", 0)
				upstream.StartTLS()
				defer upstream.Close()
				ca := filepath.Join(t.TempDir(), "ca.crt")
				cert := pem.EncodeToMemory(
					&pem.Block{Type: "CERTIFICATE", Bytes: upstream.Certificate().Raw},
				)
				if err := os.WriteFile(ca, cert, 0o600); err != nil {
					t.Fatal(err)
				}
				producers, err := NewProducers(upstream.URL+"/rows", upstream.URL+"/export", ca)
				if err != nil {
					t.Fatal(err)
				}
				handler := NewHandler(producers.Read)
				var output bytes.Buffer
				before := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
				t.Cleanup(func() { slog.SetDefault(before) })
				for i, status := range []int{200, 503, 200} {
					failed.Store(status == 503)
					response := httptest.NewRecorder()
					handler.ServeHTTP(
						response,
						httptest.NewRequestWithContext(
							t.Context(),
							http.MethodGet,
							summaryPath,
							nil,
						),
					)
					want := "{\"rows\":[{\"id\":\"a\",\"value\":\"first\"}],\"export\":{\"visitors\":12}}\n"
					if status == 503 {
						want = "a producer is unavailable\n"
						if !strings.Contains(output.String(), "input="+input) ||
							strings.Contains(output.String(), upstream.URL) ||
							strings.Contains(output.String(), "visitors") {
							t.Error("expected a safe diagnostic naming the failed input")
						}
					}
					if response.Code != status || response.Body.String() != want ||
						int(calls.Load()) != i+1 {
						t.Errorf(
							"step %d: status %d, want %d, requests %d",
							i,
							response.Code,
							status,
							calls.Load(),
						)
					}
				}
			})
		}
	}
}
