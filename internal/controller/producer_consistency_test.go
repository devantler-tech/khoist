package controller

import (
	"context"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// An update between two Gets must not invent a version offering both outputs.
func TestOneRevisionPerProducer(t *testing.T) {
	t.Parallel()
	for _, graph := range []bool{false, true} {
		t.Run(map[bool]string{true: "composition", false: "plain"}[graph], func(t *testing.T) {
			t.Parallel()
			p, c := readyCompositionPair(t)
			c.Spec.Inputs[0].Contract = nil
			second := c.Spec.Inputs[0]
			second.Name = "another-input"
			second.ProductRef.Output = "new-output"
			c.Spec.Inputs = append(c.Spec.Inputs, second)
			r := compositionReconciler(t, p, c)
			r.CompositionEnabled = func(context.Context) bool { return graph }
			reads := 0
			store := interceptCompositionReads(
				t,
				r,
				interceptor.Funcs{
					Get: func(ctx context.Context, s client.WithWatch, k client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						err := s.Get(ctx, k, obj, opts...)
						if err == nil && k.Name == p.Name {
							reads++
							if reads == 1 {
								next, ok := obj.(*data.DataProduct)
								if !ok {
									t.Fatal("expected data product")
								}
								next = next.DeepCopy()
								next.Spec.Outputs[0].Name = second.ProductRef.Output
								if err := s.Update(ctx, next); err != nil {
									t.Fatal(err)
								}
							}
						}
						return err
					},
				},
			)
			got := reconcileComposition(t, r, c)
			if reads != 1 {
				t.Errorf("%d snapshots of one producer", reads)
			}
			requireReadyCondition(t, got, metav1.ConditionFalse, "OutputNotFound")
			current := &data.DataProduct{}
			if err := store.Get(t.Context(), client.ObjectKeyFromObject(p), current); err != nil {
				t.Fatal(err)
			}
			current.Spec.Outputs = append(current.Spec.Outputs, p.Spec.Outputs[0])
			if err := store.Update(t.Context(), current); err != nil {
				t.Fatal(err)
			}
			markCompositionProducerReady(current)
			if err := store.Status().Update(t.Context(), current); err != nil {
				t.Fatal(err)
			}
			requireReadyCondition(
				t,
				reconcileComposition(t, r, c),
				metav1.ConditionTrue,
				"DependenciesReady",
			)
		})
	}
}
