// Package replay picks the random seed of the recovery tests, so that a failure can be
// run again with the same steps.
package replay

import (
	"fmt"
	"os"
	"strconv"
)

// Setting names the environment variable that repeats a failed run.
const Setting = "KHOIST_MODEL_SEED"

const usual uint64 = 918

// Seed returns the seed from Setting, or the usual one if it is not set.
func Seed() (uint64, error) {
	value := os.Getenv(Setting)
	if value == "" {
		return usual, nil
	}
	seed, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number: %w", Setting, err)
	}
	return seed, nil
}
