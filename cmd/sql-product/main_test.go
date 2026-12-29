package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMainReturnsAfterHelp(t *testing.T) {
	originalArgs := os.Args
	t.Cleanup(func() { os.Args = originalArgs })
	os.Args = []string{"sql-product", "-h"}

	main()
}

// TestRejectsTrailingArgumentsBeforeConfiguration names the first unexpected word.
func TestRejectsTrailingArgumentsBeforeConfiguration(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		arguments []string
		word      string
	}{
		{[]string{":9090"}, ":9090"},
		{[]string{"extra", "second"}, "extra"},
		{[]string{"--", "--database-host"}, "--database-host"},
	} {
		t.Run(strings.Join(test.arguments, " "), func(t *testing.T) {
			t.Parallel()

			want := "unexpected argument " + strconv.Quote(test.word)
			if err := run(t.Context(), test.arguments); err == nil ||
				!strings.Contains(err.Error(), want) ||
				!strings.Contains(err.Error(), "--listen-address") {
				t.Fatalf("unexpected argument was not reported before configuration: %v", err)
			}
		})
	}
}

// certificate writes a self-signed pair and returns a pool that trusts only it.
func certificate(t *testing.T, directory string, serial int64) *x509.CertPool {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "sql-product"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	public := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	for name, content := range map[string][]byte{
		"tls.crt": public, "tls.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}),
	} {
		if err := os.WriteFile(filepath.Join(directory, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(public)
	return pool
}

// TestServesHTTPSAndReloadsItsCertificate covers renewal, an unreachable source and a clean stop.
func TestServesHTTPSAndReloadsItsCertificate(t *testing.T) {
	directory := t.TempDir()
	first := certificate(t, directory, 1)
	reserved, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reserved.Addr().String()
	_ = reserved.Close()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	result := make(chan error, 1)
	go func() {
		result <- run(ctx, []string{
			"--listen-address", address, "--database-host", "database.invalid", "--credentials", directory,
			"--tls-cert", filepath.Join(directory, "tls.crt"), "--tls-key", filepath.Join(directory, "tls.key"),
		})
	}()
	get := func(roots *x509.CertPool, path string) (int, string, error) {
		client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13},
		}}
		request, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodGet,
			"https://"+address+path,
			nil,
		)
		if err != nil {
			return 0, "", err
		}
		request.Close = true
		response, err := client.Do(request)
		if err != nil {
			return 0, "", err
		}
		defer func() { _ = response.Body.Close() }()
		body, err := io.ReadAll(response.Body)
		return response.StatusCode, string(body), err
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, _, err := get(first, "/healthz")
		if err == nil && status == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not serving: %d %v", status, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	status, body, err := get(first, "/api/rows")
	if err != nil || status != http.StatusServiceUnavailable || body != "source unavailable\n" {
		t.Fatalf("unconfigured source: %d %q %v", status, body, err)
	}
	second := certificate(t, directory, 2)
	if status, _, err := get(second, "/healthz"); err != nil || status != http.StatusOK {
		t.Fatalf("renewed certificate is not served: %d %v", status, err)
	}
	if _, _, err := get(first, "/healthz"); err == nil {
		t.Fatal("the replaced certificate is still served")
	}
	stop()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

// TestRefusesToStartWithoutItsConfiguration reports a broken deployment at start instead of on first use.
func TestRefusesToStartWithoutItsConfiguration(t *testing.T) {
	directory := t.TempDir()
	certificate(t, directory, 1)
	valid := []string{
		"--listen-address",
		"127.0.0.1:0",
		"--tls-cert",
		filepath.Join(directory, "tls.crt"),
		"--tls-key",
		filepath.Join(directory, "tls.key"),
	}
	for name, arguments := range map[string][]string{
		"no database":    valid,
		"extra argument": append(append([]string{}, valid...), "--database-host", "db.example", "extra"),
		"no certificate": {"--listen-address", "127.0.0.1:0", "--database-host", "db.example", "--tls-cert", "/missing"},
	} {
		if err := run(t.Context(), arguments); err == nil {
			t.Errorf("%s started", name)
		}
	}
}
