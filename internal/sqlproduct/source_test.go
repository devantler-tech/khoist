package sqlproduct

import (
	"crypto/tls"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// projection writes the files that Kubernetes would mount.
func projection(t *testing.T) (*Source, string) {
	t.Helper()
	directory := t.TempDir()
	server := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	write(t, directory, "ca.crt", string(pem.EncodeToMemory(&pem.Block{
		Type: "CERTIFICATE", Bytes: server.Certificate().Raw,
	})))
	write(t, directory, "username", "sql_reader")
	write(t, directory, "password", "first")
	source, err := NewSource(
		"warehouse-rw.products.svc.cluster.local",
		"catalog",
		directory,
		filepath.Join(directory, "ca.crt"),
	)
	if err != nil {
		t.Fatal(err)
	}
	return source, directory
}

// write replaces one projected file.
func write(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestConnectionUsesOnlyTheDeploymentSettings ignores ambient PostgreSQL settings and pins verified TLS.
func TestConnectionUsesOnlyTheDeploymentSettings(t *testing.T) {
	source, directory := projection(t)
	for name, value := range map[string]string{
		"PGHOST": "elsewhere.example", "PGUSER": "postgres", "PGPASSWORD": "ambient", "PGDATABASE": "other",
		"PGSSLMODE": "disable", "PGSSLROOTCERT": "/missing", "PGOPTIONS": "-c default_transaction_read_only=off",
		"PGTARGETSESSIONATTRS": "invalid",
	} {
		t.Setenv(name, value)
	}
	config, err := source.config()
	if err != nil {
		t.Fatal(err)
	}
	if config.Host != "warehouse-rw.products.svc.cluster.local" || config.Port != 5432 ||
		config.Database != "catalog" || config.User != "sql_reader" || config.Password != "first" ||
		len(config.Fallbacks) != 0 {
		t.Fatal("the connection target changed")
	}
	if config.TLSConfig == nil || config.TLSConfig.InsecureSkipVerify ||
		config.TLSConfig.RootCAs == nil ||
		config.TLSConfig.ServerName != config.Host ||
		config.TLSConfig.MinVersion != tls.VersionTLS13 {
		t.Fatal("the database certificate is not verified")
	}
	if len(config.RuntimeParams) != 3 ||
		config.RuntimeParams["default_transaction_read_only"] != "on" ||
		config.RuntimeParams["statement_timeout"] == "" {
		t.Fatalf("session settings = %v", config.RuntimeParams)
	}
	write(t, directory, "password", "second")
	if config, err = source.config(); err != nil || config.Password != "second" {
		t.Fatal("a rotated password needs a restart")
	}
}

// TestConnectionNeedsEveryProjectedFile fails closed on a missing or unusable projection.
func TestConnectionNeedsEveryProjectedFile(t *testing.T) {
	for name, want := range map[string]error{
		"username": errCredentials, "password": errCredentials, "ca.crt": errTrust,
	} {
		for _, content := range []string{"", " \n", "\x00"} {
			source, directory := projection(t)
			write(t, directory, name, content)
			if _, err := source.config(); !errors.Is(err, want) {
				t.Errorf("%s = %q gave %v", name, content, err)
			}
		}
		source, directory := projection(t)
		if err := os.Remove(filepath.Join(directory, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := source.config(); !errors.Is(err, want) {
			t.Errorf("missing %s gave %v", name, err)
		}
	}
}

// TestSourceRejectsUnsafeTargets keeps connection options out of the fixed target.
func TestSourceRejectsUnsafeTargets(t *testing.T) {
	for _, target := range [][2]string{
		{"", "app"},
		{"localhost", "app"},
		{"/var/run/postgresql", "app"},
		{"a.example,b.example", "app"},
		{"Host.example", "app"},
		{"db.example:5432", "app"},
		{"db.example", ""},
		{"db.example", "app host=x"},
	} {
		if _, err := NewSource(target[0], target[1], "", ""); err == nil {
			t.Errorf("accepted %q", target)
		}
	}
}
