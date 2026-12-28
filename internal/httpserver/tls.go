package httpserver

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// RunTLS serves a read-only HTTPS API until ctx ends. It loads the certificate for every handshake,
// so a renewed one takes effect without a restart, and refuses to start without a valid one.
func RunTLS(ctx context.Context, address, certificate, key string, handler http.Handler) error {
	load := func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		pair, err := tls.LoadX509KeyPair(certificate, key)
		if err != nil {
			return nil, errors.New("the API certificate is unavailable")
		}
		return &pair, nil
	}
	if _, err := load(nil); err != nil {
		return err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("listen for queries: %w", err)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		// Longer than common gateways, which would otherwise reuse a connection as it closes.
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 8 << 10,
		TLSConfig:      &tls.Config{MinVersion: tls.VersionTLS13, GetCertificate: load},
	}
	return Run(
		ctx,
		server,
		func() error { return server.ServeTLS(listener, "", "") },
		10*time.Second,
	)
}
