package controller

import (
	"context"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// A finalizer can leave a deleting object visible for a long time.
func TestDeletingProductWithdrawsStatus(t *testing.T) {
	t.Parallel()
	p, c := readyCompositionPair(t)
	c.Finalizers = []string{"example.test/retain"}
	r := compositionReconciler(t, p, c)
	old := reconcileComposition(t, r, c)
	requireReadyCondition(t, old, metav1.ConditionTrue, "DependenciesReady")
	if err := r.Delete(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	store := interceptCompositionReads(
		t,
		r,
		interceptor.Funcs{
			Get: func(ctx context.Context, s client.WithWatch, key client.ObjectKey, obj client.Object, options ...client.GetOption) error {
				if key.Name != c.Name {
					t.Errorf("looked up %s for terminating product", key)
				}
				return s.Get(ctx, key, obj, options...)
			},
		},
	)
	request := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(c)}
	updated := reconcileDependencyFixture(t, r, store, request)
	requireReadyCondition(t, updated, metav1.ConditionFalse, "ProductDeleting")
	if len(updated.Status.Inputs) > 0 ||
		meta.FindStatusCondition(updated.Status.Conditions, data.ConditionCompositionReady) != nil {
		t.Fatal("obsolete healthy lineage retained")
	}
	if got := reconcileDependencyFixture(
		t,
		r,
		store,
		request,
	); got.ResourceVersion != updated.ResourceVersion {
		t.Fatal("rewrote withdrawal")
	}
}

func TestDeletionDuringStatusWrite(t *testing.T) {
	t.Parallel()
	p := testProduct("retired")
	r, store := testProductReconciler(t, p)
	r.Client = interceptor.NewClient(
		store,
		interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, s client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				if err := s.Delete(ctx, p); err != nil {
					t.Fatal(err)
				}
				return s.SubResource(sub).Update(ctx, obj, opts...)
			},
		},
	)
	got, err := r.Reconcile(
		t.Context(),
		ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)},
	)
	if err != nil || !got.IsZero() {
		t.Fatalf("retried a deleted object: %v %v", got, err)
	}
}
