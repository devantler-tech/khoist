package v1alpha1

import "testing"

// TestDataProductSchemaOmitsUI verifies that generated API artifacts exclude the retired declaration.
func TestDataProductSchemaOmitsUI(t *testing.T) {
	t.Parallel()
	for _, schema := range readDataProductSchemas(t) {
		property, ok := schema.Properties["spec"]
		if !ok {
			t.Fatal("generated DataProduct schema lacks spec")
		}
		if _, exists := property.Properties["ui"]; exists {
			t.Fatal("generated DataProduct schema still declares spec.ui")
		}
	}
}
