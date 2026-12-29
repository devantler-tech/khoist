package controller

import (
	"context"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// Force both controllers to read the same resource version before either
// writes. The loser must re-read, without a second publication or event.
func TestSimultaneousUpdates(t *testing.T) {
	t.Parallel()
	p := testConsumerWithInput("missing", "query")
	r, store := testProductReconciler(t, p)
	recorder := events.NewFakeRecorder(4)
	r.recorder = recorder
	arrived := make(chan struct{}, 2)
	proceed := make(chan struct{})
	r.Client = interceptor.NewClient(store, interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, s client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			arrived <- struct{}{}
			<-proceed
			return s.SubResource(sub).Update(ctx, obj, opts...)
		},
	})
	q := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := r.Reconcile(t.Context(), q); results <- err }()
	}
	for range 2 {
		select {
		case <-arrived:
		case err := <-results:
			close(proceed)
			t.Fatalf("reconcile ended before update: %v", err)
		}
	}
	close(proceed)
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if b != nil || !apierrors.IsConflict(a) {
		t.Fatalf("expected one winner and one conflict, got %v and %v", a, b)
	}
	checkEvent(t, recorder, "Warning DependencyNotFound")
	got := reconcileDependencyFixture(t, r, store, q)
	requireReadyCondition(t, got, metav1.ConditionFalse, "DependencyNotFound")
	if len(recorder.Events) != 0 || len(arrived) != 0 {
		t.Fatal("replayed committed transition")
	}
}
