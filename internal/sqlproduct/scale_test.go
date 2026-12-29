//go:build scale && linux

package sqlproduct

import (
	"crypto/rand"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// One in ten products has an independent SQL handler. Each receives one
// consumer GET. These queries are separate from controller reconciliation.
// Run one inventory size per test process for independent Linux peak RSS samples.
func TestSQLScale(t *testing.T) {
	if os.Getenv("KHOIST_TEST_POSTGRES") != "1" {
		t.Skip("opt in to a temporary local PostgreSQL with KHOIST_TEST_POSTGRES=1")
	}
	for _, products := range []int{10, 100, 1000} {
		t.Run(strconv.Itoa(products), func(t *testing.T) {
			admin, handlers := scaleHandlers(t, products/10)
			startSessions, startScans := backendCounts(t, admin)
			latency := make([]int64, len(handlers))
			before, _ := processUsage(t)
			start := time.Now()
			for i, handler := range handlers {
				begin := time.Now()
				response := request(t, handler, http.MethodGet, rowsPath)
				latency[i] = time.Since(begin).Microseconds()
				if response.Code != http.StatusOK ||
					response.Body.String() != "{\"rows\":[{\"id\":\"one\",\"value\":\"retained\"}]}\n" {
					t.Fatalf("read %d: status %d or incomplete result", i, response.Code)
				}
			}
			elapsed := time.Since(start)
			after, peak := processUsage(t)

			// Closed backends flush their statistics asynchronously. Exclude
			// this wait and the administrative queries from the timed interval.
			sessions, scans := backendCounts(t, admin)
			deadline := time.Now().Add(5 * time.Second)
			for (sessions-startSessions < len(handlers) || scans-startScans < len(handlers)) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
				sessions, scans = backendCounts(t, admin)
			}
			sessions -= startSessions
			scans -= startScans
			slices.Sort(latency)
			// Products, GETs, sessions, scans, elapsed, nearest-rank p50 and
			// p95, process user + system CPU (all times in μs), peak RSS (KiB).
			t.Logf("SQL_SCALE\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d", products, len(handlers),
				sessions, scans, elapsed.Microseconds(), latency[(len(latency)-1)/2],
				latency[(95*len(latency)-1)/100], (after - before).Microseconds(), peak)
			if sessions != len(handlers) || scans != len(handlers) {
				t.Fatalf(
					"expected one session and table scan per GET, got %d sessions and %d scans",
					sessions,
					scans,
				)
			}
		})
	}
}

func scaleHandlers(t *testing.T, count int) (*pgx.Conn, []http.Handler) {
	t.Helper()
	dir := t.TempDir()
	startPostgres(t, dir)
	admin, err := pgx.Connect(
		t.Context(),
		"host="+dir+" port=5432 dbname=postgres user=fixture sslmode=disable",
	)
	if err != nil {
		t.Fatal("could not connect to the private fixture socket")
	}
	t.Cleanup(func() { _ = admin.Close(t.Context()) })
	password := rand.Text()
	_, err = admin.Exec(t.Context(), "CREATE ROLE reader LOGIN PASSWORD '"+password+"';"+
		"CREATE TABLE public.catalog_rows(id text PRIMARY KEY, value text NOT NULL);"+
		"INSERT INTO public.catalog_rows VALUES ('one','retained');"+
		"GRANT SELECT ON public.catalog_rows TO reader; SELECT pg_stat_force_next_flush()")
	if err != nil {
		t.Fatalf("fixture setup requires PostgreSQL 15 or newer (%T)", err)
	}
	write(t, dir, "username", "reader")
	write(t, dir, "password", password)
	handlers := make([]http.Handler, count)
	for i := range handlers {
		source, err := NewSource(
			"127.0.0.1",
			"postgres",
			dir,
			filepath.Join(dir, "data", "server.crt"),
		)
		if err != nil {
			t.Fatal(err)
		}
		handlers[i] = NewHandler(source.Read)
	}
	return admin, handlers
}

func backendCounts(t *testing.T, admin *pgx.Conn) (int, int) {
	t.Helper()
	var sessions, scans int
	err := admin.QueryRow(t.Context(), `SELECT sessions, seq_scan + COALESCE(idx_scan, 0)
		FROM pg_stat_database CROSS JOIN pg_stat_user_tables
		WHERE datname=current_database() AND schemaname='public' AND relname='catalog_rows'`).
		Scan(&sessions, &scans)
	if err != nil {
		t.Fatalf("could not read PostgreSQL statistics (%T)", err)
	}
	return sessions, scans
}

// Linux reports maximum resident set size in KiB. RUSAGE_SELF excludes
// PostgreSQL, the compiler and any programs used to set up the fixture.
func processUsage(t *testing.T) (time.Duration, int64) {
	t.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatal(err)
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano()), usage.Maxrss
}
