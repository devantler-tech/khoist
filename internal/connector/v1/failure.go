package v1

import (
	"github.com/devantler-tech/khoist/internal/observed"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// deploymentReadFailure preserves the observation reasons. Only fixed text
// reaches status, never Kubernetes messages, transport errors or addresses.
func deploymentReadFailure(err error) Observation {
	switch {
	case apierrors.IsNotFound(err):
		return unavailable(
			"ConnectorNotFound",
			"Create the referenced connector Deployment in this product's namespace.",
		)
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return unavailable(
			"ConnectorAccessDenied",
			"Grant the controller get access to this named Deployment in the product namespace.",
		)
	default:
		return unavailable("ConnectorUnavailable", observed.Failure(err, "the Deployment"))
	}
}
