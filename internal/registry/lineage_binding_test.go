package registry

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestRound13AuditLineageAssociation excludes lineage that differs from the declared input binding.
func TestRound13AuditLineageAssociation(t *testing.T) {
	for _, scenario := range []string{"undeclared-input", "different-producer", "different-output"} {
		t.Run(scenario, func(t *testing.T) {
			p := schemaFixtureProduct()
			switch scenario {
			case "undeclared-input":
				p.Status.Inputs[0].Name = "unpublished"
			case "different-producer":
				p.Status.Inputs[0].ProductRef.Name = "different-producer"
			case "different-output":
				p.Status.Inputs[0].Output.Name = "different-output"
			}
			reader := discoveryReader{list: listing(t, p)}
			got := discoveryRequest(t, discoveryHandler(reader, true), "/api/v2/products")
			var page discoveryPage
			if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &page) != nil {
				t.Fatal("unexpected API failure")
			}
			if len(page.Products) != 0 || page.Rejected != 1 {
				t.Fatalf(
					"published disconnected lineage: descriptors=%d rejected=%d",
					len(page.Products),
					page.Rejected,
				)
			}
		})
	}
}
