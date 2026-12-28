package sqlproduct

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// request calls the handler once.
func request(t *testing.T, handler http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(t.Context(), method, target, nil))
	return response
}

// TestRowsMatchThePublishedContract keeps the response and its description in step.
func TestRowsMatchThePublishedContract(t *testing.T) {
	for name, rows := range map[string][]Row{
		"rows":  {{ID: "a", Value: "first"}, {ID: "b", Value: "second"}},
		"empty": nil,
		"at the limits": {{
			ID: strings.Repeat("æ", maxIDLength), Value: strings.Repeat("ø", maxValueLength),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			handler := NewHandler(func(context.Context) ([]Row, error) { return rows, nil })
			response := request(t, handler, http.MethodGet, rowsPath)
			var body map[string][]Row
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if response.Code != http.StatusOK || body["rows"] == nil ||
				len(body["rows"]) != len(rows) {
				t.Fatalf("status %d, body %s", response.Code, response.Body)
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("rows may be cached")
			}
		})
	}
	var document struct {
		OpenAPI string                     `json:"openapi"`
		Paths   map[string]json.RawMessage `json:"paths"`
	}
	response := request(t, NewHandler(nil), http.MethodGet, "/openapi.json")
	if err := json.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if document.OpenAPI != "3.1.0" || document.Paths[rowsPath] == nil {
		t.Fatalf("contract = %s", response.Body)
	}
}

// TestFailuresHideTheirCause keeps rows, users and hosts out of both the response and the log.
func TestFailuresHideTheirCause(t *testing.T) {
	_, connection := pgconn.Connect(t.Context(), "host=/private-host user=private-user")
	if connection == nil {
		t.Fatal("the missing socket accepted a connection")
	}
	var log bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	tooMany := make([]Row, maxRows+1)
	for _, test := range []struct {
		name, reason string
		rows         []Row
		err          error
	}{
		{name: "driver", reason: "could not be read", err: errors.New("private-host private-user")},
		{name: "connection", reason: "connection failed", err: connection},
		{name: "database", reason: "42501", err: fmt.Errorf("read: %w", &pgconn.PgError{
			Code: "42501", Message: "private-table", Detail: "private-row",
		})},
		{name: "timeout", reason: "timed out", err: context.DeadlineExceeded},
		{name: "too many", reason: "more rows", rows: tooMany},
		{name: "too long", reason: "longer", rows: []Row{{
			ID: "private-row", Value: strings.Repeat("x", maxValueLength+1),
		}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			log.Reset()
			handler := NewHandler(
				func(context.Context) ([]Row, error) { return test.rows, test.err },
			)
			response := request(t, handler, http.MethodGet, rowsPath)
			if response.Code != http.StatusServiceUnavailable ||
				response.Body.String() != "source unavailable\n" {
				t.Fatalf("status %d, body %q", response.Code, response.Body)
			}
			if !strings.Contains(log.String(), test.reason) ||
				strings.Contains(log.String(), "private") {
				t.Fatalf("log = %s", log.String())
			}
		})
	}
}

// TestOnlyTheFixedReadsAreServed refuses anything a caller could use to steer the query.
func TestOnlyTheFixedReadsAreServed(t *testing.T) {
	handler := NewHandler(func(context.Context) ([]Row, error) {
		t.Error("a refused request reached the database")
		return nil, nil
	})
	for _, test := range []struct {
		method, target string
		status         int
	}{
		{http.MethodPost, rowsPath, http.StatusMethodNotAllowed},
		{http.MethodDelete, rowsPath, http.StatusMethodNotAllowed},
		{http.MethodGet, rowsPath + "?id=1", http.StatusBadRequest},
		{http.MethodGet, rowsPath + "/a", http.StatusNotFound},
		{http.MethodGet, "/", http.StatusNotFound},
		{http.MethodGet, "/healthz", http.StatusOK},
	} {
		if got := request(t, handler, test.method, test.target).Code; got != test.status {
			t.Errorf("%s %s = %d, want %d", test.method, test.target, got, test.status)
		}
	}
}

// TestConcurrentReadsAreBounded protects the database's connection limit.
func TestConcurrentReadsAreBounded(t *testing.T) {
	entered := make(chan struct{}, maxActiveReads+1)
	release := make(chan struct{})
	handler := NewHandler(func(context.Context) ([]Row, error) {
		entered <- struct{}{}
		<-release
		return nil, nil
	})
	done := make(chan int, maxActiveReads)
	for range maxActiveReads {
		go func() {
			response := httptest.NewRecorder()
			handler.ServeHTTP(
				response,
				httptest.NewRequestWithContext(t.Context(), http.MethodGet, rowsPath, nil),
			)
			done <- response.Code
		}()
	}
	for range maxActiveReads {
		<-entered
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, rowsPath, nil))
	if response.Code != http.StatusServiceUnavailable || len(entered) != 0 {
		t.Fatalf("status %d with %d extra reads", response.Code, len(entered))
	}
	close(release)
	for range maxActiveReads {
		if code := <-done; code != http.StatusOK {
			t.Fatalf("bounded read = %d", code)
		}
	}
}
