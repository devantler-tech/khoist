package sqlproduct

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// SQLSTATE and server messages arrive over the same connection. Never log either
// verbatim. Each call gets one bounded attempt and the next call opens a fresh read.
func TestDatabaseFaultsAndRecovery(t *testing.T) {
	var output bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	for _, fault := range []struct {
		code, cause string
	}{
		{"28P01", "password"},
		{"28000", "login"},
		{"3D000", "database does not exist"},
		{"42501", "permission"},
		{"42P01", "table"},
		{"42703", "column"},
		{"42883", "column types"},
		{"25006", "read-only"},
		{"53100", "disk full"},
		{"53300", "too many connections"},
		{"57014", "cancelled"},
		{"57P01", "shutting down"},
		{"57P03", "not accepting connections"},
		{"P0001", "rejected the read"},
		{"private-sentinel", "rejected the read"},
	} {
		t.Run(fault.cause+"-"+fault.code, func(t *testing.T) {
			output.Reset()
			attempts := 0
			handler := NewHandler(func(ctx context.Context) ([]Row, error) {
				attempts++
				if due, ok := ctx.Deadline(); !ok || time.Until(due) > 5*time.Second {
					t.Fatal("missing bounded read")
				}
				if attempts == 1 {
					return []Row{
						{ID: "partial", Value: "private-sentinel"},
					}, fmt.Errorf(
						"private-sentinel: %w",
						&pgconn.PgError{
							Code:    fault.code,
							Message: "private-sentinel",
							Detail:  "private-sentinel",
						},
					)
				}
				return []Row{{ID: "retained", Value: "same"}}, nil
			})
			failed := request(t, handler, http.MethodGet, rowsPath)
			if failed.Code != 503 || failed.Body.String() != "source unavailable\n" ||
				attempts != 1 {
				t.Fatalf("failed read returned %d after %d attempts", failed.Code, attempts)
			}
			if strings.Contains(output.String(), "private-sentinel") {
				t.Error("log exposed upstream text")
			}
			if !strings.Contains(output.String(), fault.cause) {
				t.Errorf("log does not explain %s", fault.cause)
			}
			for _, path := range []string{"/healthz", "/openapi.json"} {
				if request(t, handler, http.MethodGet, path).Code != 200 || attempts != 1 {
					t.Fatalf("%s read the database or lost availability", path)
				}
			}
			recovered := request(t, handler, http.MethodGet, rowsPath)
			if recovered.Code != 200 ||
				recovered.Body.String() != "{\"rows\":[{\"id\":\"retained\",\"value\":\"same\"}]}\n" ||
				attempts != 2 {
				t.Fatal("next call did not return exactly the retained table")
			}
		})
	}
}
