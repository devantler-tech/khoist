package preflight

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/internal/catalog/catalogtest"
)

func TestDatasetPreflightAgreesWithPublishedCatalog(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(*data.DataProduct){
		"short-urn": func(p *data.DataProduct) { p.Spec.ID = "urn:x:y" },
		"long-output": func(p *data.DataProduct) {
			p.Spec.Outputs[0].URL = "https://example.test/" + strings.Repeat("x", 2049-len("https://example.test/"))
		},
		"long-contract": func(p *data.DataProduct) {
			p.Spec.Outputs[0].ContractURL = "https://example.test/" + strings.Repeat("x", 2049-len("https://example.test/"))
		},
		"wrong-profile": func(p *data.DataProduct) { p.Annotations["data.devantler.tech/dcat-type"] = "dataset" },
		"empty-profile": func(p *data.DataProduct) { p.Annotations["data.devantler.tech/dcat-type"] = "" },
		"valid":         func(*data.DataProduct) {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := product("dataset")
			p.Annotations = map[string]string{"data.devantler.tech/dcat-type": "Dataset"}
			mutate(&p)
			response := catalogtest.Get(t, "urn:example:catalog", &p)
			valid := name == "valid"
			if (response.Code == http.StatusOK) != valid {
				t.Fatalf("catalog status = %d: %s", response.Code, response.Body)
			}
			if !valid &&
				(response.Code != 422 || strings.Contains(response.Body.String(), "dcat:dataset")) {
				t.Fatal("catalog returned partial metadata")
			}
			wire := bundle(t, p)
			legacy, current := check(t, wire), selected(t, wire)
			if valid {
				if !legacy.Valid || !legacy.Complete || !current.Valid || !current.Complete ||
					len(legacy.Descriptors) != 1 || len(current.Descriptors) != 1 ||
					!strings.Contains(strings.Join(legacy.RequiredFeatures, ","), "dcat-catalog") {
					t.Fatal("publishable Dataset rejected")
				}
			} else {
				if legacy.Valid || legacy.Complete || current.Valid || current.Complete ||
					len(legacy.Descriptors) != 0 || len(current.Descriptors) != 0 {
					t.Fatal("preflight admitted an unpublishable Dataset")
				}
				for _, report := range []any{legacy, current} {
					encoded, err := json.Marshal(report)
					if err != nil || strings.Contains(string(encoded), p.Spec.Outputs[0].URL) {
						t.Fatal("rejected endpoint escaped diagnostics")
					}
				}
			}
			// Dataset-specific limits do not change ordinary registry publication.
			if name == "short-urn" || name == "long-output" || name == "long-contract" {
				p.Annotations = nil
				unannotated := check(t, bundle(t, p))
				if !unannotated.Valid || !unannotated.Complete {
					t.Fatalf(
						"ordinary product lost registry admission: %+v",
						unannotated.Diagnostics,
					)
				}
			}
		})
	}
}
