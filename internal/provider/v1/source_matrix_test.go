package v1

import (
	"context"
	"errors"
	"slices"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TestSourceFaultMatrix exercises the real dispatch, readiness and publication
// decisions. Every healthy operation must have a failing and recovering case.
func TestSourceFaultMatrix(t *testing.T) {
	t.Parallel()
	for _, profile := range sourceProfiles() {
		t.Run(profile, func(t *testing.T) {
			t.Parallel()
			faults := sourceFaults(profile)
			for _, step := range append([]string{dispatch}, sourceSteps(profile)...) {
				if !slices.ContainsFunc(faults, func(f sourceFault) bool {
					return f.step == step && f.reason != "SourceReady"
				}) {
					t.Fatalf("no fault for step %s", step)
				}
			}
			for _, fault := range faults {
				t.Run(fault.step+"/"+fault.name, func(t *testing.T) {
					t.Parallel()
					exerciseSource(t, profile, t.Context(), fault)
				})
			}
		})
	}
}

func sourceFaults(profile string) []sourceFault {
	faults := []sourceFault{
		{
			step: dispatch, name: "unknown adapter", reason: "EngineProviderUnsupported",
			change: func(s *data.ProvisionedSource) { s.Adapter = "unknown/v1" },
		},
		{
			step: dispatch, name: "missing name", reason: "SourceInvalid",
			change: func(s *data.ProvisionedSource) { s.ResourceRef.Name = "" },
		},
		{step: sourceGET, name: "missing source", reason: "SourceNotFound", read: missingObject},
		{
			step:   publicationGET,
			name:   "missing publication",
			reason: "ConnectionNotPublished",
			read:   missingObject,
		},
		{
			step:   sourceGET,
			name:   "permission revoked",
			reason: "SourceAccessDenied",
			read:   func(context.Context, client.Object) error { return apierrors.NewUnauthorized(privateMarker) },
		},
		{
			step:   publicationGET,
			name:   "metadata unavailable",
			reason: "SourceUnavailable",
			read:   func(context.Context, client.Object) error { return apierrors.NewServiceUnavailable(privateMarker) },
		},
		metadataFault(sourceGET, "deleting", "SourceDeleting", deleteSource),
		metadataFault(publicationGET, "deleting", "ConnectionNotPublished", deletePublication),
		metadataFault(publicationGET, "previous owner", "ConnectionOwnerMismatch",
			func(_ *unstructured.Unstructured, m *metav1.PartialObjectMetadata) {
				m.OwnerReferences[0].UID = "previous"
			}),
		metadataFault(
			publicationGET,
			"rotation",
			"SourceReady",
			func(_ *unstructured.Unstructured, m *metav1.PartialObjectMetadata) { m.ResourceVersion = "42" },
		),
	}
	if profile != "graph" {
		faults = append(faults, metadataFault(sourceGET, "stale generation", "SourceNotReady",
			sourceField(int64(2), "status", "observedGeneration")))
	}
	switch profile {
	case "crossplane":
		faults = append(
			faults,
			sourceFault{
				step:   discovery,
				name:   "missing API",
				reason: "SourceAPIUnavailable",
				read:   func(context.Context, client.Object) error { return errors.New(privateMarker) },
			},
			sourceFault{
				step:   discovery,
				name:   "cluster scope",
				reason: "SourceScopeUnsupported",
				scope:  meta.RESTScopeRoot,
			},
			metadataFault(sourceGET, "wrong publication namespace", "ConnectionReferenceMismatch",
				sourceField("other", "spec", "writeConnectionSecretToRef", "namespace")),
			metadataFault(sourceGET, "sync lost", "SourceNotReady", sourceField([]any{
				map[string]any{"type": "Ready", "status": "True"},
				map[string]any{"type": "Synced", "status": "False", "message": privateMarker},
			}, "status", "conditions")),
		)
	case "document":
		faults = append(
			faults,
			metadataFault(sourceGET, "paused", "SourcePaused", sourceField(true, "spec", "pause")),
			metadataFault(
				sourceGET,
				"operator error",
				"SourceFailed",
				sourceField("error", "status", "state"),
			),
			metadataFault(
				sourceGET,
				"old profile",
				"SourceVersionUnsupported",
				sourceField("1.22.0", "spec", "crVersion"),
			),
			metadataFault(
				sourceGET,
				"sharded",
				"SourceInvalid",
				sourceField(true, "spec", "sharding", "enabled"),
			),
			metadataFault(sourceGET, "password moved", "ConnectionPublicationUnsupported",
				perconaUserField("changed", "passwordSecretRef", "name")),
		)
	case "graph":
		faults = append(
			faults,
			metadataFault(
				sourceGET,
				"old image",
				"SourceVersionUnsupported",
				sourceField("arangodb:3.11", "spec", "image"),
			),
			metadataFault(
				sourceGET,
				"stale applied spec",
				"SourceNotReady",
				sourceField("old", "status", "appliedVersion"),
			),
			metadataFault(
				sourceGET,
				"member stopping",
				"SourceNotReady",
				arangoMemberCondition("Terminating"),
			),
			metadataFault(
				sourceGET,
				"credentials changed",
				"SourceFailed",
				arangoCondition("SecretsChanged", "True"),
			),
			metadataFault(sourceGET, "operator credential", "ConnectionPublicationUnsupported",
				sourceField("lineage-reader", "status", "accepted-spec", "license", "secretName")),
			metadataFault(
				publicationGET,
				"writer",
				"ConnectionPublicationUnsupported",
				arangoAnnotation("arango-access", "read-write"),
			),
		)
	case "sql", "hybrid-document", "hybrid-graph":
		faults = append(faults, metadataFault(sourceGET, "primary moving", "SourceNotReady",
			sourceField("warehouse-2", "status", "targetPrimary")))
		if profile == "sql" {
			faults = append(
				faults,
				metadataFault(sourceGET, "custom bootstrap", "ConnectionPublicationUnsupported",
					sourceField("other", "spec", "bootstrap", "initdb", "secret", "name")),
			)
		} else {
			faults = append(
				faults,
				metadataFault(
					sourceGET,
					"image drift",
					"SourceProfileUnsupported",
					sourceField("old", "status", "image"),
				),
				metadataFault(sourceGET, "reserved credential", "SourceInvalid",
					sourceField("warehouse-reader", "spec", "superuserSecret", "name")),
				metadataFault(publicationGET, "stale grant", "ConnectionPublicationUnsupported",
					func(_ *unstructured.Unstructured, m *metav1.PartialObjectMetadata) {
						m.Annotations["data.devantler.tech/cnpg-hybrid-source-generation"] = "2"
					}),
			)
		}
		if profile == "hybrid-graph" {
			faults = append(
				faults,
				metadataFault(sourceGET, "missing AGE preload", "SourceProfileUnsupported",
					sourceField([]any{}, "spec", "postgresql", "shared_preload_libraries")),
			)
		}
	}
	return faults
}

func missingObject(context.Context, client.Object) error {
	return apierrors.NewNotFound(schema.GroupResource{Resource: "databases"}, privateMarker)
}

func metadataFault(
	step, name, reason string,
	change func(*unstructured.Unstructured, *metav1.PartialObjectMetadata),
) sourceFault {
	return sourceFault{
		step:   step,
		name:   name,
		reason: reason,
		read: func(_ context.Context, obj client.Object) error {
			switch target := obj.(type) {
			case *unstructured.Unstructured:
				change(target, nil)
			case *metav1.PartialObjectMetadata:
				change(nil, target)
			}
			return nil
		},
	}
}
