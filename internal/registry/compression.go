package registry

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// The registry serves bounded, pre-validated documents. Negotiate compression
// after those bounds are checked and leave small replies and failures alone.
// It belongs to discovery: with that gate off, every reply is as before.
func compressRegistry(next http.Handler, enabled func(context.Context) bool) http.HandlerFunc {
	writers := &sync.Pool{New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	}}
	return func(w http.ResponseWriter, r *http.Request) {
		if enabled == nil || !enabled(r.Context()) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		if r.Method != http.MethodGet || !acceptsGzip(r.Header.Values("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		response := &registryResponse{ResponseWriter: w, writers: writers}
		next.ServeHTTP(response, r)
		if gz := response.gz; gz != nil {
			_ = gz.Close()
			gz.Reset(io.Discard)
			writers.Put(gz)
		}
	}
}

// Opt in only on an explicit gzip offer with a positive quality.
func acceptsGzip(headers []string) bool {
	for _, header := range headers {
		for offer := range strings.SplitSeq(header, ",") {
			name, param, weighted := strings.Cut(offer, ";")
			if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
				continue
			}
			if !weighted {
				return true
			}
			key, value, ok := strings.Cut(strings.TrimSpace(param), "=")
			q, err := strconv.ParseFloat(value, 64)
			return ok && strings.EqualFold(key, "q") && err == nil && q > 0 && q <= 1
		}
	}
	return false
}

type registryResponse struct {
	http.ResponseWriter
	writers *sync.Pool
	gz      *gzip.Writer
	sent    bool
}

func (w *registryResponse) WriteHeader(status int) {
	w.sent = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *registryResponse) Write(data []byte) (int, error) {
	if !w.sent && len(data) >= 1024 && w.Header().Get("Content-Encoding") == "" {
		if gz, ok := w.writers.Get().(*gzip.Writer); ok {
			w.Header().Del("Content-Length")
			w.Header().Set("Content-Encoding", "gzip")
			w.gz = gz
			gz.Reset(w.ResponseWriter)
		}
	}
	w.sent = true
	if w.gz != nil {
		return w.gz.Write(data)
	}
	return w.ResponseWriter.Write(data)
}
