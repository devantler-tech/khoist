package controller

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// Even a successful Get is unusable after the deadline or for a different object.
func TestProducerSnapshotBoundaries(t *testing.T) {
	t.Parallel()
	for _, graph := range []bool{false, true} {
		for _, fault := range []string{"wrong name", "wrong namespace", "late response"} {
			t.Run(
				map[bool]string{false: "plain", true: "composition"}[graph]+"/"+fault,
				func(t *testing.T) {
					t.Parallel()
					synctest.Test(t, func(t *testing.T) {
						producer, consumer := readyCompositionPair(t)
						consumer.Spec.Inputs[0].Contract = nil
						r := compositionReconciler(t, producer, consumer)
						r.CompositionEnabled = func(context.Context) bool { return graph }
						inject := true
						store := interceptCompositionReads(
							t,
							r,
							interceptor.Funcs{
								Get: func(ctx context.Context, s client.WithWatch, key client.ObjectKey, obj client.Object, options ...client.GetOption) error {
									err := s.Get(ctx, key, obj, options...)
									if err != nil || key.Name != producer.Name || !inject {
										return err
									}
									switch fault {
									case "wrong name":
										obj.SetName("different")
									case "wrong namespace":
										obj.SetNamespace("other")
									case "late response":
										time.Sleep(6 * time.Second)
									}
									return nil
								},
							},
						)
						req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(consumer)}
						if _, err := r.Reconcile(t.Context(), req); err == nil {
							t.Error("expected a retry for an invalid producer response")
						}
						var got data.DataProduct
						if err := store.Get(t.Context(), req.NamespacedName, &got); err != nil {
							t.Fatal(err)
						}
						requireReadyCondition(
							t,
							&got,
							metav1.ConditionFalse,
							"DependencyUnavailable",
						)
						if graph &&
							(len(got.Status.Inputs) != 1 || got.Status.Inputs[0].Ready || got.Status.Inputs[0].Owner != nil) {
							t.Error("copied invalid dependency into lineage")
						}
						inject = false
						requireReadyCondition(
							t,
							reconcileDependencyFixture(t, r, store, req),
							metav1.ConditionTrue,
							"DependenciesReady",
						)
					})
				},
			)
		}
	}
}
