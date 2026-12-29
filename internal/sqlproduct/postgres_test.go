package sqlproduct

import (
	"bytes"
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A fresh PostgreSQL instance owns the production port on loopback. Administrative
// SQL only uses this test's private socket. Never accept an existing database URL.
func TestLocalPostgresRecovery(t *testing.T) {
	if os.Getenv("KHOIST_TEST_POSTGRES") != "1" {
		t.Skip("opt in with KHOIST_TEST_POSTGRES=1")
	}
	dir := t.TempDir()
	control := startPostgres(t, dir)
	admin, err := pgx.Connect(
		t.Context(),
		"host="+dir+" port=5432 dbname=postgres user=fixture sslmode=disable",
	)
	if err != nil {
		t.Fatal("could not connect to the private fixture socket")
	}
	defer func() { _ = admin.Close(t.Context()) }()
	run := func(query string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, query); err != nil {
			t.Fatalf("fixture operation failed (%T)", err)
		}
	}
	oldPass, newPass := rand.Text(), rand.Text()
	run("CREATE ROLE reader LOGIN PASSWORD '" + oldPass + "';" +
		"CREATE TABLE public.catalog_rows(id text PRIMARY KEY, value text NOT NULL);" +
		"INSERT INTO public.catalog_rows VALUES ('one','retained');" +
		"GRANT SELECT ON public.catalog_rows TO reader")
	write(t, dir, "username", "reader")
	write(t, dir, "password", oldPass)
	source, err := NewSource("127.0.0.1", "postgres", dir, filepath.Join(dir, "data", "server.crt"))
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(source.Read)
	var output bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	defer slog.SetDefault(before)
	check := func(expected string) {
		t.Helper()
		output.Reset()
		got := request(t, handler, http.MethodGet, rowsPath)
		if expected == "" {
			if got.Code != 200 ||
				got.Body.String() != "{\"rows\":[{\"id\":\"one\",\"value\":\"retained\"}]}\n" {
				t.Fatal("retained record did not recover exactly once")
			}
			return
		}
		for _, value := range []string{oldPass, newPass, "127.0.0.1", "retained"} {
			if strings.Contains(output.String(), value) {
				t.Fatal("private detail in log")
			}
		}
		if got.Code != 503 || got.Body.String() != "source unavailable\n" ||
			!strings.Contains(output.String(), expected) {
			t.Errorf("status %d or diagnostic did not match %s", got.Code, expected)
		}
	}
	check("")
	const hide = "ALTER TABLE catalog_rows RENAME TO saved;"
	const grant = "GRANT SELECT ON catalog_rows TO reader"
	const restore = "DROP VIEW catalog_rows; ALTER TABLE saved RENAME TO catalog_rows"
	// Raise the actual SQLSTATE from the server without exhausting the host's disk.
	run("CREATE FUNCTION full_disk() RETURNS text LANGUAGE plpgsql AS $$ " +
		"BEGIN RAISE SQLSTATE '53100' USING MESSAGE = 'retained'; END; $$")
	for _, fault := range []struct{ name, breakSQL, reason, repairSQL string }{
		{"read-only", "ALTER ROLE reader SET default_transaction_read_only = on", "", "ALTER ROLE reader RESET default_transaction_read_only"},
		{"permission", "REVOKE SELECT ON catalog_rows FROM reader", "42501", "GRANT SELECT ON catalog_rows TO reader"},
		{"missing table", "ALTER TABLE catalog_rows RENAME TO saved", "42P01", "ALTER TABLE saved RENAME TO catalog_rows"},
		{"missing column", "ALTER TABLE catalog_rows RENAME value TO saved", "42703", "ALTER TABLE catalog_rows RENAME saved TO value"},
		{"schema change", "ALTER TABLE catalog_rows ADD COLUMN extra int", "", "ALTER TABLE catalog_rows DROP COLUMN extra"},
		{"type changed", hide + "CREATE VIEW catalog_rows AS SELECT id, 1 AS value FROM saved;" + grant, "42883", restore},
		{"disk full", hide + "CREATE VIEW catalog_rows AS SELECT id, full_disk() AS value FROM saved;" + grant, "53100", restore},
		{"slow read", "BEGIN; LOCK TABLE catalog_rows IN ACCESS EXCLUSIVE MODE", "57014", "ROLLBACK"},
	} {
		t.Log(fault.name)
		run(fault.breakSQL)
		check(fault.reason)
		run(fault.repairSQL)
		check("")
	}
	t.Log("rotated password")
	run("ALTER ROLE reader PASSWORD '" + newPass + "'")
	check("28P01")
	write(t, dir, "password", newPass)
	check("")
	if err := admin.Close(t.Context()); err != nil {
		t.Fatal("closing fixture socket")
	}
	t.Log("server stopped and restarted")
	control("stop")
	check("connection failed")
	control("start")
	check("")
}

// startPostgres confines the server and its generated credentials to the test.
func startPostgres(t *testing.T, dir string) func(string) {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "PG") {
			t.Setenv(key, "")
		}
	}
	tool := func(name string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 30*time.Second)
		defer cancel()
		// #nosec G204 -- Only fixed, locally installed fixture tools with test-owned paths.
		command := exec.CommandContext(ctx, name, args...)
		command.Dir = dir
		if err := command.Run(); err != nil {
			t.Fatalf("local %s: %v", name, err)
		}
	}
	tool(
		"initdb",
		"-D",
		"data",
		"--no-sync",
		"--no-locale",
		"--encoding=UTF8",
		"-U",
		"fixture",
		"--auth-local=trust",
		"--auth-host=scram-sha-256",
	)
	tool(
		"openssl",
		"req",
		"-new",
		"-x509",
		"-newkey",
		"rsa:2048",
		"-nodes",
		"-days",
		"1",
		"-subj",
		"/CN=fixture",
		"-addext",
		"subjectAltName=IP:127.0.0.1",
		"-keyout",
		"data/server.key",
		"-out",
		"data/server.crt",
	)
	write(
		t,
		filepath.Join(dir, "data"),
		"postgresql.auto.conf",
		"ssl=on\nlisten_addresses='127.0.0.1'\nport=5432\nunix_socket_directories='"+strings.ReplaceAll(
			dir,
			"'",
			"''",
		)+"'\n",
	)
	running := false
	control := func(action string) {
		tool("pg_ctl", "-D", "data", "-l", "postgres.log", "-w", "-t", "15", action)
		running = action == "start"
	}
	t.Cleanup(func() {
		if running {
			control("stop")
		}
	})
	control("start")
	return control
}
