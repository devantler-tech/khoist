package registry

import (
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPublicHealthAdvice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ reason, want string }{
		{"ConnectorNotReady", "connector"},
		{"ConnectorScaledToZero", "zero"},
		{"ContractOutputNotFound", "output"},
		{"SourceNotFound", "source"},
		{"DependencyNotReady", "upstream"},
		{"private-detail", healthExplanation("not-ready")},
	} {
		p := registryProduct()
		c := &p.Status.Conditions[0]
		c.Status = metav1.ConditionFalse
		c.Reason = tc.reason
		c.Message = "private-detail"
		d := portableDescriptorFor(p)
		if d.Ready || !strings.Contains(d.Readiness.Message, tc.want) ||
			strings.Contains(d.Readiness.Message, "private-detail") {
			t.Errorf("%s: %+v", tc.reason, d.Readiness)
		}
		p.Generation++
		if stale := portableDescriptorFor(
			p,
		); stale.Readiness.Message != healthExplanation(
			"stale",
		) {
			t.Fatal("gave advice from a previous generation")
		}
	}
}
