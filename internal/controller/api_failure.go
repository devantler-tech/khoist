package controller

import (
	"github.com/devantler-tech/khoist/internal/observed"
)

// Keep errors.Is, errors.As and Kubernetes retry classification without sending
// raw response bodies or transport addresses to the reconciliation logger.
type safeAPIError struct{ cause error }

func (e safeAPIError) Error() string { return apiFailureMessage(e.cause) }
func (e safeAPIError) Unwrap() error { return e.cause }

func apiFailureMessage(err error) string {
	return observed.Failure(err, "data products")
}
