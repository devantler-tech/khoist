package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// A failed reverse lookup drops the only notification, including a deletion.
func TestMissedProducerWatch(t *testing.T) {
	t.Parallel()
	for _, healthy := range []bool{false, true} {
		t.Run(
			map[bool]string{true: "miss deletion", false: "miss recovery"}[healthy],
			func(t *testing.T) {
				t.Parallel()
				producer := testProduct("warehouse")
				consumer := testConsumerWithInput(producer.Name, "query")
				markCompositionProducerReady(producer)
				r, store := testProductReconciler(t, consumer)
				r.ObservationInterval = 3 * time.Second
				r.Client = interceptor.NewClient(
					store,
					interceptor.Funcs{
						List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
							return errors.New("list unavailable")
						},
					},
				)
				ctx := t.Context()
				if healthy {
					if err := store.Create(ctx, producer); err != nil {
						t.Fatal(err)
					}
				}
				req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(consumer)}
				result, err := r.Reconcile(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
				if healthy {
					if err := store.Delete(ctx, producer); err != nil {
						t.Fatal(err)
					}
				} else if err := store.Create(ctx, producer); err != nil {
					t.Fatal(err)
				}
				if got := r.requestsForDependency(ctx, producer); len(got) != 0 {
					t.Fatal("expected watch mapping failure")
				}
				if result.RequeueAfter != r.ObservationInterval {
					t.Fatalf("no scheduled reconciliation after lost event: %v", result)
				}
				got := reconcileDependencyFixture(t, r, store, req)
				if healthy {
					requireReadyCondition(t, got, metav1.ConditionFalse, "DependencyNotFound")
				} else {
					requireReadyCondition(t, got, metav1.ConditionTrue, "DependenciesReady")
				}
			},
		)
	}
}

// A failed write must not back off past the interval used to detect recovery.
func TestRetryBurstIsBounded(t *testing.T) {
	t.Parallel()
	for _, interval := range []time.Duration{time.Second, DefaultObservationInterval} {
		r := &DataProductReconciler{ObservationInterval: interval}
		limiter := r.retryLimiter()
		key := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(testProduct("customer"))}
		for i := range 16 {
			if got, want := limiter.When(
				key,
			), min(
				interval,
				(250*time.Millisecond)<<i,
			); got != want {
				t.Fatalf("failure %d: delay %v, want %v", i, got, want)
			}
		}
		limiter.Forget(key)
		if limiter.NumRequeues(key) != 0 || limiter.When(key) != 250*time.Millisecond {
			t.Fatal("failure count survived successful recovery")
		}
	}
}
