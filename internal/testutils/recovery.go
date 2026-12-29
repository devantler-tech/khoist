// Package testutils provides shared support for KHoist's tests.
package testutils

import (
	"os"
	"strconv"
	"testing"
)

// RecoveryModelSeed reads and reports the reproducible seed used by a recovery model.
func RecoveryModelSeed(t *testing.T, sequences int) uint64 {
	t.Helper()
	seed := uint64(918)
	if value := os.Getenv("KHOIST_MODEL_SEED"); value != "" {
		parsed, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seed = parsed
	}
	t.Logf("KHOIST_MODEL_SEED=%d sequences=%d", seed, sequences)
	return seed
}
