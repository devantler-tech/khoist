package v1

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// completionFixture supplies each provider's healthy resource and owned connection metadata.
func completionFixture(
	t *testing.T,
	profile string,
) (*unstructured.Unstructured, *metav1.PartialObjectMetadata, data.ProvisionedSource) {
	t.Helper()
	switch profile {
	case "sql":
		c, s := cnpgFixture(t)
		return c, s, cnpgSource()
	case "document":
		c, s := perconaFixture(t)
		return c, s, perconaSource()
	case "graph":
		c, s := arangoFixture(t)
		return c, s, arangoSource()
	case "hybrid-document":
		c, s := hybridDocumentFixture(t)
		return c, s, hybridDocumentSource()
	case "hybrid-graph":
		c, s := hybridDocumentFixture(t)
		setHybridAGEProfile(t, c, s, "graph")
		source := hybridDocumentSource()
		source.Engine.Type = "graph"
		return c, s, source
	case "crossplane":
		c := &unstructured.Unstructured{}
		if err := c.UnmarshalJSON(
			[]byte(
				`{"apiVersion":"database.example.org/v1alpha1","kind":"Database","metadata":{"name":"warehouse","namespace":"products","uid":"source-uid","generation":3},"spec":{"writeConnectionSecretToRef":{"name":"warehouse-connection"}},"status":{"conditions":[{"type":"Ready","status":"True"},{"type":"Synced","status":"True"}]}}`,
			),
		); err != nil {
			t.Fatal(err)
		}
		s := &metav1.PartialObjectMetadata{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "warehouse-connection",
				Namespace: "products",
				OwnerReferences: []metav1.OwnerReference{
					{
						APIVersion: "database.example.org/v1alpha1",
						Kind:       "Database",
						Name:       "warehouse",
						UID:        "source-uid",
					},
				},
			},
		}
		return c, s, databaseSource()
	default:
		t.Fatalf("unknown source fixture %q", profile)
		return nil, nil, data.ProvisionedSource{}
	}
}

// TestProviderCompletionHonorsContext interrupts discovery and both GETs.
// Virtual time keeps late successes deterministic under the race detector.
func TestProviderCompletionHonorsContext(t *testing.T) {
	t.Parallel()
	for _, profile := range sourceProfiles() {
		for _, step := range append([]string{dispatch}, sourceSteps(profile)...) {
			for _, boundary := range []string{"cancelled", "deadline"} {
				t.Run(profile+"/"+step+"/"+boundary, func(t *testing.T) {
					t.Parallel()
					synctest.Test(t, func(t *testing.T) {
						ctx, cancel := context.WithTimeout(t.Context(), time.Second)
						defer cancel()
						finish := func(context.Context, client.Object) error {
							if boundary == "cancelled" {
								cancel()
							} else {
								time.Sleep(time.Second)
							}
							return nil
						}
						if step == dispatch {
							_ = finish(ctx, nil)
						}
						got := exerciseSource(t, profile, ctx, sourceFault{
							step: step, reason: "SourceUnavailable", read: finish,
						})
						if (boundary == "cancelled") != strings.Contains(
							got.Message,
							"cancelled",
						) ||
							(boundary == "deadline") != strings.Contains(got.Message, "timed out") {
							t.Fatal("cancellation and timeout guidance must be distinct")
						}
					})
				})
			}
		}
	}
}

// A slow API must not gain a second five-second budget for the publication.
func TestProviderSharedDeadline(t *testing.T) {
	t.Parallel()
	for _, profile := range sourceProfiles() {
		t.Run(profile, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				exerciseSource(t, profile, t.Context(), sourceFault{
					step: sourceGET, reason: "SourceUnavailable",
					read: func(ctx context.Context, _ client.Object) error {
						if deadline, ok := ctx.Deadline(); !ok ||
							time.Until(deadline) != 5*time.Second {
							t.Fatal("source read has no five-second budget")
						}
						time.Sleep(5 * time.Second)
						return nil
					},
				})
			})
		})
	}
}
