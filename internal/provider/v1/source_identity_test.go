package v1

import (
	"context"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"
)

// An exact request does not, by itself, prove that the reply identifies the
// requested object. A different publication may even have the same owner.
func TestSourceResponseIdentity(t *testing.T) {
	t.Parallel()
	for _, profile := range sourceProfiles() {
		for _, tc := range []struct {
			step, change string
			mutate       func(client.Object)
		}{
			{sourceGET, "namespace", func(o client.Object) { o.SetNamespace("other") }},
			{sourceGET, "name", func(o client.Object) { o.SetName("other") }},
			{sourceGET, "kind", func(o client.Object) {
				gvk := o.GetObjectKind().GroupVersionKind()
				gvk.Kind = "AnotherKind"
				o.GetObjectKind().SetGroupVersionKind(gvk)
			}},
			{publicationGET, "namespace", func(o client.Object) { o.SetNamespace("other") }},
			{publicationGET, "name", func(o client.Object) { o.SetName("other") }},
		} {
			t.Run(profile+"/"+tc.step+"/"+tc.change, func(t *testing.T) {
				t.Parallel()
				exerciseSource(t, profile, t.Context(), sourceFault{
					step: tc.step, reason: "SourceUnavailable",
					read: func(_ context.Context, obj client.Object) error {
						tc.mutate(obj)
						return nil
					},
				})
			})
		}
	}
}

// A real uncached client accepts mismatched metadata in a successful response.
// Check both GETs at the HTTP boundary without requesting any Secret data.
func TestSourceResponseOverHTTP(t *testing.T) {
	t.Parallel()
	for _, step := range []string{sourceGET, publicationGET} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			resource, publication := cnpgFixture(t)
			if step == sourceGET {
				resource.SetNamespace("other")
			} else {
				publication.SetName("other")
			}
			host, requests := startObservationServer(
				t,
				observationResponse{
					path: "/apis/postgresql.cnpg.io/v1/namespaces/products/clusters/warehouse",
					body: resource,
				},
				observationResponse{
					path: "/api/v1/namespaces/products/secrets/warehouse-app",
					body: publication,
				},
				privateMarker,
			)
			requireObservation(
				t,
				observeProduct(t, host, cnpgSource()),
				"SourceUnavailable",
				privateMarker,
			)
			if step == sourceGET && len(requests()) != 1 {
				t.Fatal("read publication after a mismatched source")
			}
		})
	}
}
