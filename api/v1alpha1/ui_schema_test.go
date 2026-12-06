package v1alpha1

import (
	"os"
	"testing"

	"k8s.io/kube-openapi/pkg/validation/spec"
	"sigs.k8s.io/yaml"
)

// TestDataProductSchemaOmitsUI verifies that generated API artifacts exclude the retired declaration.
func TestDataProductSchemaOmitsUI(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../config/crd/bases/data.devantler.tech_dataproducts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var crd struct {
		Spec struct {
			Versions []struct {
				Schema struct {
					OpenAPI spec.Schema `json:"openAPIV3Schema"`
				} `json:"schema"`
			} `json:"versions"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(data, &crd); err != nil {
		t.Fatal(err)
	}
	if len(crd.Spec.Versions) == 0 {
		t.Fatal("generated DataProduct schema lacks versions")
	}
	for _, version := range crd.Spec.Versions {
		property, ok := version.Schema.OpenAPI.Properties["spec"]
		if !ok {
			t.Fatal("generated DataProduct schema lacks spec")
		}
		if _, exists := property.Properties["ui"]; exists {
			t.Fatal("generated DataProduct schema still declares spec.ui")
		}
	}
}
