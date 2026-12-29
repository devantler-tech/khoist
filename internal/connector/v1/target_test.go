package v1

import (
	"context"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// literalTargetReader returns a fully rolled out probe configured with exactly
// the declared URL. Even this must not certify a target the probe will refuse.
type literalTargetReader struct {
	completedDeploymentReader
	target string
	reads  int
}

func (r *literalTargetReader) Get(
	ctx context.Context,
	key client.ObjectKey,
	object client.Object,
	options ...client.GetOption,
) error {
	r.reads++
	if err := r.completedDeploymentReader.Get(ctx, key, object, options...); err != nil {
		return err
	}
	if d, ok := object.(*appsv1.Deployment); ok {
		d.Spec.Template.Spec.Containers[0].Env[0].Value = r.target
	}
	return nil
}

func TestContractTargetAdmission(t *testing.T) {
	t.Parallel()
	for name, target := range map[string]string{
		"insecure":       "http://private.invalid/schema",
		"missing-host":   "https:///private",
		"user-info":      "https://fictional@private.invalid/schema",
		"query":          "https://private.invalid/schema?key=fictional",
		"empty-query":    "https://private.invalid/schema?",
		"fragment":       "https://private.invalid/schema#private",
		"empty-fragment": "https://private.invalid/schema#",
		"backslash":      "https://private.invalid/a\\b",
		"malformed":      "https://private.invalid/%zz",
		"expansion":      "https://private.invalid/$(VAR)",
		"collapse":       "https://private.invalid/$$",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			reader := &literalTargetReader{
				completedDeploymentReader: completedDeploymentReader{
					finish: func(context.Context) {},
				},
				target: target,
			}
			observer := Deployment{Reader: reader}
			ref := data.ConnectorResourceReference{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
				Name:       "probe",
			}
			got := observer.ObserveContract(t.Context(), "products", ref, target)
			if got.Ready || got.Reason != "ContractProbeConfigurationMismatch" ||
				reader.reads != 0 ||
				strings.Contains(got.Message, "private") ||
				strings.Contains(got.Message, "fictional") {
				t.Fatalf(
					"invalid target: reason=%s ready=%t reads=%d",
					got.Reason,
					got.Ready,
					reader.reads,
				)
			}
			reader.target = "https://example.test/schema%23%3F%5C%24%24"
			got = observer.ObserveContract(t.Context(), "products", ref, reader.target)
			if !got.Ready || got.Reason != "ContractProbeReady" || reader.reads != 1 {
				t.Fatalf("corrected target: %+v reads=%d", got, reader.reads)
			}
		})
	}
}
