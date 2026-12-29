package controller

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestDependencyFailureExplainsCause(t *testing.T) {
	t.Parallel()
	const private = "fictional-private-diagnostic"
	resource := schema.GroupResource{Group: data.GroupVersion.Group, Resource: "dataproducts"}
	for _, ex := range []struct {
		name, word string
		failure    error
	}{
		{"denied", "denied", apierrors.NewForbidden(resource, "p", errors.New(private))},
		{"conflict", "conflict", apierrors.NewConflict(resource, "p", errors.New(private))},
		{"timeout", "timed out", apierrors.NewTimeoutError(private, 1)},
		{"interrupted", "interrupted", io.ErrUnexpectedEOF},
		{"offline", "unavailable", apierrors.NewServiceUnavailable(private)},
	} {
		for _, gate := range []string{"disabled", "enabled"} {
			t.Run(gate+"/"+ex.name, func(t *testing.T) {
				t.Parallel()
				p, c := readyCompositionPair(t)
				c.Spec.Inputs[0].Contract = nil
				markCompositionProducerReady(c)
				store := dependencyFixtureStore(t, p, c)
				reader := &dependencyBoundaryClient{
					Client:    store,
					failedKey: client.ObjectKeyFromObject(p),
					readError: ex.failure,
				}
				r := dependencyBoundaryReconciler(reader, gate)
				q := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(c)}
				res, err := r.Reconcile(t.Context(), q)
				if !errors.Is(err, ex.failure) {
					t.Fatalf("lost error type: %v", err)
				}
				if strings.Contains(err.Error(), private) {
					t.Error("raw diagnostic returned for controller logging")
				}
				if !res.IsZero() {
					t.Errorf("queue ignores result on error: %v", res)
				}
				if err := store.Get(t.Context(), q.NamespacedName, c); err != nil {
					t.Fatal(err)
				}
				cond := requireReadyCondition(t, c, metav1.ConditionFalse, "DependencyUnavailable")
				if !strings.Contains(strings.ToLower(cond.Message), ex.word) ||
					strings.Contains(cond.Message, private) {
					t.Errorf("unhelpful status: %q", cond.Message)
				}
				reader.readError = nil
				requireReadyCondition(
					t,
					reconcileDependencyFixture(t, r, store, q),
					metav1.ConditionTrue,
					"DependenciesReady",
				)
			})
		}
	}
}

func TestProductReadAndWriteErrorsStayPrivate(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"read", "publish"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			p := testProduct("p")
			r, store := testProductReconciler(t, p)
			fault := apierrors.NewTimeoutError("https://fictional@host.invalid/?token=fictional", 1)
			hooks := interceptor.Funcs{}
			if stage == "read" {
				hooks.Get = func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return fault
				}
			} else {
				hooks.SubResourceUpdate = func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
					return fault
				}
			}
			r.Client = interceptor.NewClient(store, hooks)
			res, err := r.Reconcile(
				t.Context(),
				ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)},
			)
			if !apierrors.IsTimeout(err) || !res.IsZero() ||
				strings.Contains(err.Error(), "fictional") ||
				!strings.Contains(err.Error(), "timed out") {
				t.Fatal("expected a safe, typed timeout")
			}
		})
	}
}
