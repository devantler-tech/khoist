package observed

import (
	"context"
	"errors"
	"io"
	"net"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Failure describes a Kubernetes error using only a fixed target label.
// Never include response bodies, endpoint addresses or operator messages.
func Failure(err error, target string) string {
	var transport net.Error
	switch {
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return "Kubernetes denied access to " + target + ". Check the controller identity and permissions."
	case errors.Is(err, errIdentity):
		return "The Kubernetes API returned the wrong object for " + target + ". Check API routing and the resource reference."
	case apierrors.IsConflict(err):
		return "Kubernetes reported a conflict for " + target + ". Wait for the next observation."
	case errors.Is(err, context.DeadlineExceeded),
		apierrors.IsTimeout(err),
		apierrors.IsServerTimeout(err),
		errors.As(err, &transport) && transport.Timeout():
		return "The Kubernetes API request for " + target + " timed out. Check API availability."
	case errors.Is(err, context.Canceled):
		return "The request for " + target + " was cancelled. Wait for the next observation."
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return "The Kubernetes API response for " + target + " was interrupted. Check connectivity."
	case apierrors.IsTooManyRequests(err):
		return "The Kubernetes API rate limit blocked the request for " + target + ". Check API load."
	case apierrors.IsNotAcceptable(err):
		return "The Kubernetes API cannot provide " + target + " in the required format. Check API support."
	default:
		return "The Kubernetes API is unavailable for " + target + ". Check connectivity and controller access."
	}
}
