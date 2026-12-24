package composedproduct

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

const (
	summaryPath     = "/api/summary"
	maxActiveReads  = 4
	readTimeout     = 5 * time.Second
	contractVersion = "1.0.0"
)

// NewHandler publishes the composition. Callers choose no producer, and no failure detail reaches them.
func NewHandler(read func(context.Context) (*Composition, error)) http.Handler {
	active := make(chan struct{}, maxActiveReads)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, contract())
	})
	mux.HandleFunc(summaryPath, func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
		defer cancel()
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		case <-ctx.Done():
			unavailable(w, ctx.Err())
			return
		}
		result, err := read(ctx)
		if err != nil {
			unavailable(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, result)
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
}

// unavailable answers with one fixed message and logs the failing input with a fixed reason.
func unavailable(w http.ResponseWriter, err error) {
	input := ""
	var failed *producerError
	if errors.As(err, &failed) {
		input = failed.input
	}
	slog.Warn("producer unavailable", "input", input, "reason", reason(err))
	http.Error(w, "a producer is unavailable", http.StatusServiceUnavailable)
}

// reason never repeats a transport error, which can quote addresses.
func reason(err error) string {
	for _, known := range []error{errTrust, errAnswer, errContract} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "the read timed out"
	case errors.Is(err, context.Canceled):
		return "the caller cancelled the read"
	default:
		return "the connection failed"
	}
}

// writeJSON writes one bounded response; a client that disconnects needs no further handling.
func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

// contract describes the composed result without exposing the producers' addresses.
func contract() map[string]any {
	text := map[string]any{"type": "string"}
	return map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]string{"title": "Composed summary", "version": contractVersion},
		"paths": map[string]any{summaryPath: map[string]any{"get": map[string]any{
			"operationId": "getSummary",
			"summary":     "Return the rows and the export of two products in one complete answer",
			"responses": map[string]any{
				"200": map[string]any{
					"description": "Both inputs, complete",
					"content": map[string]any{"application/json": map[string]any{
						"schema": map[string]any{
							"type":     "object",
							"required": []string{"rows", "export"},
							"properties": map[string]any{
								"rows": map[string]any{
									"type": "array",
									"items": map[string]any{
										"type":       "object",
										"required":   []string{"id", "value"},
										"properties": map[string]any{"id": text, "value": text},
									},
								},
								"export": map[string]any{
									"description": "The export product's JSON value, unchanged",
								},
							},
						},
					}},
				},
				"503": map[string]string{
					"description": "A producer is unavailable or no longer compatible",
				},
			},
		}}},
	}
}
