package v1

import (
	"context"
	"slices"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	provisioner "github.com/devantler-tech/khoist/internal/provisioner/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Registry dispatch is local. Only Crossplane needs discovery. After that, every
// supported profile must read the source and only then the publication metadata.
const (
	dispatch       = "dispatch"
	discovery      = "discovery"
	sourceGET      = "source"
	publicationGET = "publication"
	privateMarker  = "synthetic-private-marker"
)

func sourceProfiles() []string {
	return []string{"sql", "document", "graph", "hybrid-document", "hybrid-graph", "crossplane"}
}

func sourceSteps(profile string) []string {
	if profile == "crossplane" {
		return []string{discovery, sourceGET, publicationGET}
	}
	return []string{sourceGET, publicationGET}
}

type sourceFault struct {
	step, name, reason string
	scope              meta.RESTScope
	change             func(*data.ProvisionedSource)
	read               func(context.Context, client.Object) error
}

// sourceTrial owns no mutable API client. Each call returns an isolated copy,
// so a failed poll and the next observation use the same intact source.
type sourceTrial struct {
	meta.RESTMapper
	client.Reader
	t           *testing.T
	resource    *unstructured.Unstructured
	publication *metav1.PartialObjectMetadata
	fault       sourceFault
	trace       []string
}

func (s *sourceTrial) RESTMapping(
	gk schema.GroupKind, versions ...string,
) (*meta.RESTMapping, error) {
	s.trace = append(s.trace, discovery)
	if s.fault.step == discovery {
		if s.fault.scope != nil {
			return &meta.RESTMapping{Scope: s.fault.scope}, nil
		}
		if err := s.fault.read(s.t.Context(), nil); err != nil {
			return nil, err
		}
	}
	return s.RESTMapper.RESTMapping(gk, versions...)
}

func (s *sourceTrial) Get(
	ctx context.Context,
	key client.ObjectKey,
	obj client.Object,
	_ ...client.GetOption,
) error {
	var step string
	switch target := obj.(type) {
	case *unstructured.Unstructured:
		step = sourceGET
		if key != client.ObjectKeyFromObject(s.resource) ||
			target.GroupVersionKind() != s.resource.GroupVersionKind() {
			s.t.Fatal("observation left the declared source")
		}
		s.resource.DeepCopyInto(target)
	case *metav1.PartialObjectMetadata:
		step = publicationGET
		if key != client.ObjectKeyFromObject(s.publication) ||
			target.GroupVersionKind() != (schema.GroupVersionKind{Version: "v1", Kind: "Secret"}) {
			s.t.Fatal("observation left the declared Secret metadata")
		}
		s.publication.DeepCopyInto(target)
	default:
		s.t.Fatalf("unexpected object type %T", target)
	}
	s.trace = append(s.trace, step)
	if s.fault.step == step {
		return s.fault.read(ctx, obj)
	}
	return nil
}

// exerciseSource checks a healthy observation, withdrawal at exactly one
// boundary and fresh recovery through the same registry. Any extra, reordered
// or missing API operation breaks the trace, even if the answer is unchanged.
func exerciseSource(
	t *testing.T,
	profile string,
	ctx context.Context,
	fault sourceFault,
) provisioner.Observation {
	t.Helper()
	resource, publication, source := completionFixture(t, profile)
	resource.SetAnnotations(map[string]string{"note": privateMarker})
	publication.SetLabels(map[string]string{"note": privateMarker})
	trial := &sourceTrial{
		t:           t,
		RESTMapper:  databaseMapper(),
		resource:    resource,
		publication: publication,
	}
	registry := Registry{Reader: trial}
	if source.Engine == nil {
		registry = Registry{LegacyReader: trial, Mapper: trial}
	}
	steps := sourceSteps(profile)
	check := func(ctx context.Context, input data.ProvisionedSource, reason string, want []string) provisioner.Observation {
		t.Helper()
		trial.trace = nil
		got := registry.Observe(ctx, "products", input)
		if got.Message == "" || strings.Contains(got.Message+got.Reason, privateMarker) {
			t.Fatal("missing or private observation details")
		}
		if got.Reason != reason || got.Ready != (reason == "SourceReady") ||
			!slices.Equal(trial.trace, want) {
			t.Fatalf(
				"got %s (ready=%t) via %v, want %s via %v",
				got.Reason,
				got.Ready,
				trial.trace,
				reason,
				want,
			)
		}
		return got
	}
	// Healthy polls are independent of cancellation injected into the failed poll.
	healthy := context.WithoutCancel(ctx)
	initial := check(healthy, source, "SourceReady", steps)
	broken := *source.DeepCopy()
	if fault.change != nil {
		fault.change(&broken)
	}
	trial.fault = fault
	stop := slices.Index(steps, fault.step)
	if stop < 0 && fault.step != dispatch {
		t.Fatalf("unregistered step %q", fault.step)
	}
	failed := check(ctx, broken, fault.reason, steps[:stop+1])
	if fault.reason == "SourceReady" && failed != initial {
		t.Fatal("metadata rotation changed the public observation")
	}
	trial.fault = sourceFault{}
	if recovered := check(healthy, source, "SourceReady", steps); recovered != initial {
		t.Fatal("healthy observation changed after recovery")
	}
	return failed
}
