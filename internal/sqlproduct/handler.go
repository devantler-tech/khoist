// Package sqlproduct serves one PostgreSQL table as a fixed, read-only data product.
package sqlproduct

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	rowsPath        = "/api/rows"
	maxRows         = 100
	maxIDLength     = 128
	maxValueLength  = 1024
	maxActiveReads  = 4
	readTimeout     = 5 * time.Second
	contractVersion = "1.0.0"
)

var (
	errTooManyRows = errors.New("the table has more rows than the contract allows")
	errRowTooLong  = errors.New("a row is longer than the contract allows")
	errCredentials = errors.New("the reader credentials are unavailable")
	errTrust       = errors.New("the database CA certificate is unavailable")
)

// Row is one published record.
type Row struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// NewHandler publishes the fixed query. Callers never supply SQL, and no failure detail reaches them.
func NewHandler(read func(context.Context) ([]Row, error)) http.Handler {
	// This package may import only the standard library and pgx (.golangci.yml, sql-product), so it repeats
	// the request handling of internal/composedproduct instead of sharing it.
	// jscpd:ignore-start
	active := make(chan struct{}, maxActiveReads)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, contract())
	})
	mux.HandleFunc(rowsPath, func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
		defer cancel()
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		case <-ctx.Done():
			unavailable(w, ctx.Err())
			return
		}
		// jscpd:ignore-end
		rows, err := read(ctx)
		if err == nil {
			err = validate(rows)
		}
		if err != nil {
			unavailable(w, err)
			return
		}
		if rows == nil {
			rows = []Row{}
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, map[string][]Row{"rows": rows})
		// jscpd:ignore-start
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" {
			http.Error(w, "query parameters are unsupported", http.StatusBadRequest)
			return
		}
		mux.ServeHTTP(w, r)
	})
	// jscpd:ignore-end
}

// validate refuses a result outside the published contract instead of shortening it silently.
func validate(rows []Row) error {
	if len(rows) > maxRows {
		return errTooManyRows
	}
	for _, row := range rows {
		if utf8.RuneCountInString(row.ID) > maxIDLength ||
			utf8.RuneCountInString(row.Value) > maxValueLength {
			return errRowTooLong
		}
	}
	return nil
}

// unavailable answers with one fixed message and logs only a reason that cannot hold data or credentials.
func unavailable(w http.ResponseWriter, err error) {
	slog.Warn("source unavailable", "reason", reason(err))
	http.Error(w, "source unavailable", http.StatusServiceUnavailable)
}

// reason maps a failure to a fixed description; driver messages can quote rows, users and hosts.
func reason(err error) string {
	for _, known := range []error{errTooManyRows, errRowTooLong, errCredentials, errTrust} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	var failure *pgconn.PgError
	var connection *pgconn.ConnectError
	switch {
	case errors.As(err, &failure):
		return "PostgreSQL rejected the read with code " + failure.Code
	case errors.Is(err, context.DeadlineExceeded):
		return "the read timed out"
	case errors.Is(err, context.Canceled):
		return "the caller cancelled the read"
	case errors.As(err, &connection):
		return "the database connection failed"
	default:
		return "the rows could not be read; check that the table and its columns match the contract"
	}
}

// writeJSON writes one bounded response; a client that disconnects needs no further handling.
func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

// contract describes the query and its limits without exposing the database.
func contract() map[string]any {
	text := func(limit int) map[string]any {
		return map[string]any{"type": "string", "maxLength": limit}
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]string{"title": "PostgreSQL rows", "version": contractVersion},
		"paths": map[string]any{rowsPath: map[string]any{"get": map[string]any{
			"operationId": "listRows",
			"summary":     "List every published row, ordered by ID",
			"responses": map[string]any{
				"200": map[string]any{
					"description": "The published rows",
					"content": map[string]any{"application/json": map[string]any{
						"schema": map[string]any{
							"type":     "object",
							"required": []string{"rows"},
							"properties": map[string]any{"rows": map[string]any{
								"type":     "array",
								"maxItems": maxRows,
								"items": map[string]any{
									"type":     "object",
									"required": []string{"id", "value"},
									"properties": map[string]any{
										"id":    text(maxIDLength),
										"value": text(maxValueLength),
									},
								},
							}},
						},
					}},
				},
				"503": map[string]string{"description": "The source is unavailable"},
			},
		}}},
	}
}
