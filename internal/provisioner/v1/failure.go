package v1

import (
	"github.com/devantler-tech/khoist/internal/observed"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// SourceReadFailure keeps the adapter's own provisioning advice for missing resources.
func SourceReadFailure(err error, missingMessage string) Observation {
	if apierrors.IsNotFound(err) {
		return unavailable("SourceNotFound", missingMessage)
	}
	return readFailure(err, "the source")
}

// PublicationReadFailure keeps a missing publication distinct from a missing source.
func PublicationReadFailure(err error, missingMessage string) Observation {
	if apierrors.IsNotFound(err) {
		return unavailable("ConnectionNotPublished", missingMessage)
	}
	return readFailure(err, "the connection Secret metadata")
}

// Only fixed target descriptions and guidance may enter product status. API
// errors can contain credentials, request addresses and operator messages.
func readFailure(err error, target string) Observation {
	reason := "SourceUnavailable"
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		reason = "SourceAccessDenied"
	}
	return unavailable(reason, observed.Failure(err, target))
}
