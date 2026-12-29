package controller

import (
	"errors"
	"io"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func TestSourceCauseSurvivesCompositionReadError(t *testing.T) {
	t.Parallel()
	producer, c := readyCompositionPair(t)
	declareSQLSource(t, c)
	store := dependencyFixtureStore(t, c)
	reader := &dependencyBoundaryClient{
		Client:    store,
		failedKey: client.ObjectKeyFromObject(producer),
		readError: io.ErrUnexpectedEOF,
	}
	r := dependencyBoundaryReconciler(reader, "enabled")
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(c)}
	_, err := r.Reconcile(t.Context(), req)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("missing retry error: %v", err)
	}
	if err := store.Get(t.Context(), req.NamespacedName, c); err != nil {
		t.Fatal(err)
	}
	requireReadyCondition(t, c, metav1.ConditionFalse, "SourceFeatureDisabled")
}
