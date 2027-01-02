package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIsolatedControlPlane(t *testing.T) {
	t.Setenv("USE_EXISTING_CLUSTER", "true")
	t.Setenv("KUBEBUILDER_ASSETS", "/unrelated")
	t.Setenv("TEST_ASSET_KUBE_APISERVER", "/unrelated/server")
	dir := t.TempDir()
	server := controlPlane(dir)
	if server.UseExistingCluster == nil || *server.UseExistingCluster {
		t.Fatal("the example must always start its own server")
	}
	if server.ControlPlane.GetAPIServer().Path != filepath.Join(dir, "kube-apiserver") ||
		server.ControlPlane.Etcd.Path != filepath.Join(dir, "etcd") {
		t.Fatal("the example must only start the downloaded binaries")
	}
}

func TestLocalHarbour(t *testing.T) {
	dir := t.TempDir()
	server, err := harbour(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	output, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = output.Close() }()
	certificate, err := output.ReadFile("ca.crt")
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		t.Fatal("ca.crt does not contain a valid certificate")
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		server.URL+"/api/observations?station=nordhavn", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("Harbour request using ca.crt: %v", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("Harbour returned %d", response.StatusCode)
	}

	untrustedTransport := transport.Clone()
	untrustedTransport.TLSClientConfig.RootCAs = x509.NewCertPool()
	defer untrustedTransport.CloseIdleConnections()
	untrustedClient := &http.Client{Transport: untrustedTransport, Timeout: client.Timeout}
	untrustedResponse, err := untrustedClient.Do(request.Clone(t.Context()))
	if untrustedResponse != nil {
		_ = untrustedResponse.Body.Close()
	}
	var unknownAuthority x509.UnknownAuthorityError
	if !errors.As(err, &unknownAuthority) {
		t.Fatalf("Harbour request without ca.crt: want unknown certificate authority, got %v", err)
	}
}
