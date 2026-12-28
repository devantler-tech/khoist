package main

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"
)

// probeTransport makes connection establishment expire before the whole HTTP request.
// A client-wide cancellation otherwise hides the TCP dial error needed by denial evidence.
func probeTransport(config *tls.Config) *http.Transport {
	return &http.Transport{
		TLSClientConfig:     config,
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
		TLSHandshakeTimeout: 3 * time.Second,
	}
}

// networkDenial accepts only TCP establishment timeouts and excludes DNS failures.
func networkDenial(err error) bool {
	var failure *net.OpError
	var dnsFailure *net.DNSError
	return errors.As(err, &failure) && failure.Op == "dial" && failure.Net == "tcp" &&
		!errors.As(err, &dnsFailure) && failure.Timeout()
}

// probeClient bounds one published query and never follows a redirect.
func probeClient(config *tls.Config) *http.Client {
	return &http.Client{
		Transport:     probeTransport(config),
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// queryBody requires a successful response and reads its bounded body.
func queryBody(response *http.Response) ([]byte, error) {
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("published query unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 16385))
	if err != nil || len(body) > 16384 {
		return nil, errors.New("invalid query response size")
	}
	return body, nil
}

// serveQueries serves one bounded read-only API over TLS until the process is asked to stop.
func serveQueries(handler http.Handler, minimumTLS uint16) error {
	server := &http.Server{
		Addr:              ":8443",
		Handler:           handler,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      8 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    8192,
		TLSConfig:         &tls.Config{MinVersion: minimumTLS},
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	err := server.ListenAndServeTLS("/query-tls/tls.crt", "/query-tls/tls.key")
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
