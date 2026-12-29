package controller

import (
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Source metadata may have passed an earlier, less strict admission schema.
func TestLineageDoesNotCopyPrivateURLs(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"identity", "owner", "query", "contract"} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			p, c := readyCompositionPair(t)
			healthy := p.DeepCopy()
			switch field {
			case "identity":
				p.Spec.ID = "https://identity.example.test/product?signature=fictional"
			case "owner":
				p.Spec.Owner.URL = "https://fictional@owner.example.test"
			case "query":
				p.Spec.Outputs[0].URL += "?signature=fictional"
			case "contract":
				p.Spec.Outputs[0].ContractURL += "#fictional"
			}
			r := compositionReconciler(t, p, c)
			got := reconcileComposition(t, r, c)
			raw, err := json.Marshal(got.Status)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "fictional") {
				t.Error("private address copied into lineage")
			}
			requireReadyCondition(t, got, metav1.ConditionFalse, "DependencyMetadataInvalid")
			if len(got.Status.Inputs) != 1 || got.Status.Inputs[0].Ready ||
				got.Status.Inputs[0].Output != nil ||
				got.Status.Inputs[0].Owner != nil {
				t.Fatal("published partial lineage")
			}
			current := p.DeepCopy()
			if err := r.Get(t.Context(), client.ObjectKeyFromObject(p), current); err != nil {
				t.Fatal(err)
			}
			current.Spec = healthy.Spec
			if err := r.Update(t.Context(), current); err != nil {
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
