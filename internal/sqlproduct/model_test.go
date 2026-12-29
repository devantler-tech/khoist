package sqlproduct

import (
	"bytes"
	"context"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// Model the table revision independently of availability. An upstream change
// can land during an outage. Recovery must expose that revision, with neither
// the earlier answer nor the prefix a failed driver read managed to return.
func TestSQLRecoveryModel(t *testing.T) {
	seed := uint64(918)
	if value := os.Getenv("KHOIST_MODEL_SEED"); value != "" {
		parsed, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seed = parsed
	}
	const sequences = 10_000
	t.Logf("KHOIST_MODEL_SEED=%d sequences=%d", seed, sequences)
	type fault struct{ code, reason string }
	failures := []fault{
		{"28P01", "password"},
		{"53100", "disk full"},
		{"57014", "cancelled"},
		{"42P01", "table"},
		{"42703", "column"},
		{"42883", "column types"},
		{"57P01", "shutting down"},
		{"private-detail", "rejected the read"},
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	var rows []Row
	var failure fault
	calls := 0
	handler := NewHandler(func(context.Context) ([]Row, error) {
		calls++
		if failure.code != "" {
			return rows[:1], &pgconn.PgError{Code: failure.code, Message: "private-detail"}
		}
		return rows, nil
	})
	actions := []string{"read", "update", "fail", "repair"}
	for seq := range sequences {
		rng := rand.New(
			rand.NewPCG(seed, uint64(seq)),
		) // #nosec G404 -- Reproducible test sequences.
		trace := []string{"read", "fail", "", "", "", "repair"}
		revision := seq * len(trace)
		for step, action := range trace {
			if action == "" {
				action = actions[rng.IntN(len(actions))]
			}
			switch action {
			case "update":
				revision++
			case "fail":
				failure = failures[rng.IntN(len(failures))]
				action = failure.reason
			case "repair":
				failure = fault{}
			}
			trace[step] = action
			version := strconv.Itoa(revision)
			rows = []Row{{ID: "a", Value: "retained"}, {ID: "b", Value: version}}
			status := http.StatusOK
			want := "{\"rows\":[{\"id\":\"a\",\"value\":\"retained\"},{\"id\":\"b\",\"value\":\"" + version + "\"}]}\n"
			if failure.reason != "" {
				status, want = http.StatusServiceUnavailable, "source unavailable\n"
			}
			logs.Reset()
			calls = 0
			got := request(t, handler, http.MethodGet, rowsPath)
			if got.Code != status || got.Body.String() != want || calls != 1 {
				t.Fatalf(
					"KHOIST_MODEL_SEED=%d sequence=%d steps=%v: expected one complete response, status=%d want=%d attempts=%d",
					seed,
					seq,
					trace[:step+1],
					got.Code,
					status,
					calls,
				)
			}
			diagnosis := logs.String()
			if !strings.Contains(diagnosis, failure.reason) ||
				strings.Contains(
					diagnosis,
					"private-detail",
				) || strings.Contains(diagnosis, "retained") {
				t.Fatalf(
					"KHOIST_MODEL_SEED=%d sequence=%d steps=%v: missing or unsafe diagnostic for %q",
					seed,
					seq,
					trace[:step+1],
					failure.reason,
				)
			}
		}
	}
}
