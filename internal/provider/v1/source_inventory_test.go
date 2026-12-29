package v1

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/config/crd"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// TestSourceDispatchInventory probes every combination of the shipped enums.
// A registered combination reaches adapter validation, even without a reader.
// Keep the valid inputs in completionFixture, independent of production dispatch.
func TestSourceDispatchInventory(t *testing.T) {
	t.Parallel()
	var definition apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(crd.DataProductSchema(), &definition); err != nil {
		t.Fatal(err)
	}
	if len(definition.Spec.Versions) == 0 {
		t.Fatal("no source schema versions")
	}
	type selection struct {
		adapter string
		engine  data.EngineSelection
	}
	tested := map[selection]bool{}
	for _, profile := range sourceProfiles() {
		_, _, source := completionFixture(t, profile)
		input := selection{adapter: source.Adapter}
		if source.Engine != nil {
			input.engine = *source.Engine
		}
		tested[input] = true
	}

	for _, version := range definition.Spec.Versions {
		spec := version.Schema.OpenAPIV3Schema.Properties["spec"]
		source := spec.Properties["source"].Properties
		engine := source["engine"].Properties
		values := func(field apiextensionsv1.JSONSchemaProps) []string {
			t.Helper()
			if len(field.Enum) == 0 {
				t.Fatal("source selection needs a bounded enum")
			}
			var values []string
			for _, entry := range field.Enum {
				var value string
				if err := json.Unmarshal(entry.Raw, &value); err != nil {
					t.Fatal(err)
				}
				values = append(values, value)
			}
			return values
		}
		engines := []data.EngineSelection{{}}
		for _, api := range values(engine["apiVersion"]) {
			for _, model := range values(engine["type"]) {
				for _, provider := range values(engine["provider"]) {
					engines = append(
						engines,
						data.EngineSelection{APIVersion: api, Type: model, Provider: provider},
					)
				}
			}
		}
		covered := 0
		for _, adapter := range values(source["adapter"]) {
			for _, choice := range engines {
				input := data.ProvisionedSource{Adapter: adapter}
				if choice.Type != "" {
					input.Engine = &choice
				}
				result := (&Registry{}).Observe(t.Context(), "products", input)
				registered := result.Reason != "EngineProviderUnsupported"
				if registered != tested[selection{adapter, choice}] {
					t.Errorf("fault inventory disagrees with dispatch for %s %+v", adapter, choice)
				}
				if registered {
					covered++
				}
			}
		}
		if covered != len(tested) {
			t.Fatalf("tested source selection missing from %s", version.Name)
		}
	}
}

// A new public observation reason needs a case that actually reaches it.
// Keep this independent of docs and provider messages.
func TestSourceStatusInventory(t *testing.T) {
	t.Parallel()
	reached := map[string]bool{}
	for _, profile := range sourceProfiles() {
		for _, fault := range sourceFaults(profile) {
			reached[fault.reason] = true
		}
	}
	reason := regexp.MustCompile(`^"(Source|Connection|EngineProvider)[A-Z][a-zA-Z]+"$`)
	for _, dir := range []string{".", "../../provisioner/v1"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("cannot inventory %s: %v", dir, err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(
				token.NewFileSet(),
				name,
				nil,
				parser.SkipObjectResolution,
			)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				literal, ok := n.(*ast.BasicLit)
				if ok && reason.MatchString(literal.Value) &&
					!reached[strings.Trim(literal.Value, "\"")] {
					t.Errorf("%s: no fault matrix case for %s", name, literal.Value)
				}
				return true
			})
		}
	}
}
