package v1alpha1

import (
	"os"
	"testing"

	"k8s.io/kube-openapi/pkg/validation/spec"
	"sigs.k8s.io/yaml"
)

func readDataProductSchemas(t *testing.T) []*spec.Schema {
	t.Helper()

	data, err := os.ReadFile("../../config/crd/bases/data.devantler.tech_dataproducts.yaml")
	if err != nil {
		t.Fatal(err)
	}

	var crd struct {
		Spec struct {
			Versions []struct {
				Name   string `json:"name"`
				Schema struct {
					OpenAPI *spec.Schema `json:"openAPIV3Schema"`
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

	schemas := make([]*spec.Schema, 0, len(crd.Spec.Versions))
	for _, version := range crd.Spec.Versions {
		if version.Schema.OpenAPI == nil {
			t.Fatalf("generated DataProduct version %q lacks an OpenAPI schema", version.Name)
		}
		schemas = append(schemas, version.Schema.OpenAPI)
	}
	return schemas
}
