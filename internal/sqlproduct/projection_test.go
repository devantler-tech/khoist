//go:build unix

package sqlproduct

import (
	"context"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/devantler-tech/khoist/internal/composedproduct"
)

// A bad projection must not strand all read slots waiting for a writer that
// never arrives. Use private named pipes and restore each original file in place.
func TestUnreadableProjectionRecovery(t *testing.T) {
	source, dir := projection(t)
	config := func() error { _, err := source.config(); return err }
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"rows\":[]}")
	}))
	defer server.Close()
	write(t, dir, "input.crt", string(pem.EncodeToMemory(&pem.Block{
		Type: "CERTIFICATE", Bytes: server.Certificate().Raw,
	})))
	inputs, err := composedproduct.NewProducers(
		server.URL,
		server.URL,
		filepath.Join(dir, "input.crt"),
	)
	if err != nil {
		t.Fatal(err)
	}
	read := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, err := inputs.Read(ctx)
		return err
	}
	for _, test := range []struct {
		file, cause string
		check       func() error
	}{
		{"username", "credentials", config},
		{"password", "credentials", config},
		{"ca.crt", "CA certificate", config},
		{"input.crt", "CA certificate", read},
	} {
		t.Run(test.file, func(t *testing.T) {
			path := filepath.Join(dir, test.file)
			if err := os.Rename(path, path+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- test.check() }()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), test.cause) ||
					strings.Contains(err.Error(), dir) {
					t.Errorf("missing safe %s diagnostic", test.cause)
				}
			case <-time.After(time.Second):
				t.Error("configuration read is waiting for a pipe writer")
				// Release a blocking reader on regression.
				// #nosec G304 G703 -- This pipe was created in the test's private directory.
				writer, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK, 0)
				if err != nil {
					t.Fatal(err)
				}
				_ = writer.Close()
				select {
				case err := <-done:
					if err == nil {
						t.Error("accepted a pipe as a projected file")
					}
				case <-time.After(time.Second):
					t.Fatal("blocked worker did not exit")
				}
			}
			if err := os.Rename(path+".saved", path); err != nil {
				t.Fatal(err)
			}
			if err := test.check(); err != nil {
				t.Error("did not recover after the file was restored")
			}
		})
	}
}
