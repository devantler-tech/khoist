package v1

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type failingDeploymentReader struct {
	completedDeploymentReader
	err error
}

func (r *failingDeploymentReader) Get(
	ctx context.Context,
	key client.ObjectKey,
	obj client.Object,
	opts ...client.GetOption,
) error {
	if r.err != nil {
		return r.err
	}
	return r.completedDeploymentReader.Get(ctx, key, obj, opts...)
}

func TestDeploymentReadCause(t *testing.T) {
	t.Parallel()
	const private = "https://user@host.invalid/?key=fictional"
	ref := data.ConnectorResourceReference{APIVersion: "apps/v1", Kind: "Deployment", Name: "probe"}
	resource := appsv1.Resource("deployments")
	for _, tt := range []struct {
		name, cause string
		err         error
	}{
		{"conflict", "conflict", apierrors.NewConflict(resource, ref.Name, errors.New(private))},
		{"limit", "limit", apierrors.NewTooManyRequests(private, 30)},
		{"timeout", "timed out", apierrors.NewTimeoutError(private, 1)},
		{"server-timeout", "timed out", apierrors.NewServerTimeout(resource, "get", 1)},
		{"deadline", "timed out", context.DeadlineExceeded},
		{"transport", "timed out", &net.DNSError{Name: private, IsTimeout: true}},
		{"cancelled", "cancel", context.Canceled},
		{"truncated", "interrupted", io.ErrUnexpectedEOF},
		{"closed", "interrupted", io.EOF},
		{"offline", "unavailable", apierrors.NewServiceUnavailable(private)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reader := &failingDeploymentReader{
				completedDeploymentReader: completedDeploymentReader{
					finish: func(context.Context) {},
				},
			}
			d := Deployment{Reader: reader}
			for _, prefix := range []string{"Connector", "ContractProbe"} {
				for _, err := range []error{tt.err, nil} {
					reader.err = err
					var got Observation
					if prefix == "Connector" {
						got = d.Observe(
							t.Context(),
							"products",
							data.Connector{Adapter: "deployment/v1", ResourceRef: ref},
						)
					} else {
						got = d.ObserveContract(
							t.Context(),
							"products",
							ref,
							"https://example.test/schema",
						)
					}
					if err == nil {
						if !got.Ready || got.Reason != prefix+"Ready" {
							t.Fatalf("no recovery: %+v", got)
						}
						continue
					}
					if got.Ready || got.Reason != prefix+"Unavailable" ||
						!strings.Contains(got.Message, "Deployment") ||
						!strings.Contains(strings.ToLower(got.Message), tt.cause) ||
						strings.Contains(got.Message, "fictional") {
						t.Errorf(
							"%s: expected a safe Deployment message naming %q",
							got.Reason,
							tt.cause,
						)
					}
				}
			}
		})
	}
}
