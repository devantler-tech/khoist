package v1alpha1

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"sigs.k8s.io/yaml"
)

const (
	editorSchemaURL  = "https://khoist.devantler.tech/schemas/dataproduct-v1alpha1.json"
	editorSchemaPath = "../../website/public/schemas/dataproduct-v1alpha1.json"
	publishedExample = "../../website/public/examples/harbour-product.yaml"
)

// editorSchema turns the generated CRD into the JSON Schema that editors load for a declaration.
func editorSchema(t *testing.T) []byte {
	t.Helper()
	schemas := readDataProductSchemas(t)
	if len(schemas) != 1 {
		t.Fatal("publish one editor schema for each DataProduct version")
	}
	data, err := json.Marshal(schemas[0])
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	forEditor(root)
	properties, ok := root["properties"].(map[string]any)
	if !ok {
		t.Fatal("the DataProduct schema lacks properties")
	}
	delete(properties, "status") // The controller writes it, so a declaration never has it.
	properties["apiVersion"] = map[string]any{"const": "data.devantler.tech/v1alpha1"}
	properties["kind"] = map[string]any{"const": "DataProduct"}
	text := map[string]any{"type": "string"}
	texts := map[string]any{"type": "object", "additionalProperties": text}
	properties["metadata"] = map[string]any{
		"type":     "object",
		"required": []string{"name"},
		"properties": map[string]any{
			"name":        text,
			"namespace":   text,
			"labels":      texts,
			"annotations": texts,
			"finalizers":  map[string]any{"type": "array", "items": text},
			"ownerReferences": map[string]any{
				"type":  "array",
				"items": map[string]any{"type": "object"},
			},
		},
		"additionalProperties": false,
	}
	root["required"] = []string{"apiVersion", "kind", "metadata", "spec"}
	root["$schema"] = "http://json-schema.org/draft-07/schema#"
	root["$id"] = editorSchemaURL
	root["title"] = "KHoist DataProduct v1alpha1"

	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(root); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// forEditor drops what only Kubernetes reads, and refuses unknown fields as product-check does.
func forEditor(schema map[string]any) {
	for key := range schema {
		if strings.HasPrefix(key, "x-kubernetes-") {
			delete(schema, key)
		}
	}
	delete(schema, "format")
	if pattern, ok := schema["pattern"].(string); ok {
		// JavaScript has no [:space:].
		schema["pattern"] = strings.ReplaceAll(pattern, "[^[:space:]]", `\S`)
	}
	if properties, ok := schema["properties"].(map[string]any); ok {
		schema["additionalProperties"] = false
		for _, property := range properties {
			if child, ok := property.(map[string]any); ok {
				forEditor(child)
			}
		}
	}
	for _, key := range []string{"items", "additionalProperties"} {
		if child, ok := schema[key].(map[string]any); ok {
			forEditor(child)
		}
	}
}

func TestPublishedEditorSchemaMatchesTheCRD(t *testing.T) {
	want := editorSchema(t)
	if os.Getenv("UPDATE_EDITOR_SCHEMA") != "" {
		if err := os.WriteFile(editorSchemaPath, want, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(editorSchemaPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal(
			"the editor schema differs from the CRD; run UPDATE_EDITOR_SCHEMA=1 go test ./api/v1alpha1 -run EditorSchema",
		)
	}
	if regexp.MustCompile(`"pattern": ".*\[:`).Match(got) {
		t.Fatal("an editor can't read a POSIX character class")
	}
}

func compiledEditorSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	var document any
	if err := json.Unmarshal(editorSchema(t), &document); err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(editorSchemaURL, document); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(editorSchemaURL)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

func TestEditorSchemaNamesTheWrongField(t *testing.T) {
	schema := compiledEditorSchema(t)
	example, err := os.ReadFile(publishedExample)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(
		string(example),
		"# yaml-language-server: $schema="+editorSchemaURL+"\n",
	) {
		t.Error("the published example doesn't name the editor schema")
	}

	for _, tc := range []struct{ name, old, changed, field string }{
		{"published example", "", "", ""},
		{"unknown protocol", "protocol: OpenAPI", "protocol: not a protocol", "/spec/outputs/0/protocol"},
		{"short version", "version: v1.0.0", "version: v1", "/spec/version"},
		{"address without https", "url: https://api", "url: http://api", "/spec/outputs/0/url"},
		{"misspelled field", "  owner:", "  owners:", "/spec"},
		{"misspelled metadata", "  namespace:", "  names:", "/metadata"},
		{"other kind", "kind: DataProduct", "kind: Product", "/kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := string(example)
			if tc.old != "" && strings.Count(text, tc.old) != 1 {
				t.Fatalf("the example has no single %q", tc.old)
			}
			var value any
			if err := yaml.Unmarshal(
				[]byte(strings.Replace(text, tc.old, tc.changed, 1)),
				&value,
			); err != nil {
				t.Fatal(err)
			}
			err := schema.Validate(value)
			if tc.field == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var invalid *jsonschema.ValidationError
			if !errors.As(err, &invalid) || len(invalid.Causes) == 0 {
				t.Fatalf("want a finding at %s, got %v", tc.field, err)
			}
			if at := "/" + strings.Join(invalid.Causes[0].InstanceLocation, "/"); at != tc.field {
				t.Fatalf("the finding is at %s, want %s", at, tc.field)
			}
		})
	}
}

func TestEditorSchemaAcceptsTheDocumentedDeclarations(t *testing.T) {
	schema := compiledEditorSchema(t)
	files, err := filepath.Glob("../../docs/examples/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, file := range files {
		data, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range strings.Split("\n"+string(data), "\n---") {
			var value map[string]any
			if err := yaml.Unmarshal([]byte(part), &value); err != nil {
				t.Fatal(file, err)
			}
			if value["kind"] != "DataProduct" {
				continue
			}
			checked++
			if err := schema.Validate(value); err != nil {
				t.Errorf("%s: %v", file, err)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no documented declaration was checked")
	}
}
