// Package skill checks the AI skill in skills/khoist against the program it describes.
package skill

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/devantler-tech/khoist/config/crd"
	"github.com/devantler-tech/khoist/internal/preflight"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

const root = "../.."

var (
	yamlBlock = regexp.MustCompile("(?s)```yaml\n(.*?)```")
	command   = regexp.MustCompile(
		`([A-Z_]+)=true go run github\.com/devantler-tech/khoist/cmd/([a-z-]+)@main([^\n]*)`,
	)
	option   = regexp.MustCompile(`--([a-z-]+)`)
	shown    = regexp.MustCompile("`(--[a-z][^`]*)`")
	reason   = regexp.MustCompile("(?m)^\\| `([A-Za-z]+)`")
	resource = regexp.MustCompile(
		"kubectl --namespace products (?:get|describe|delete) ([a-z]+) |`([a-z]+\\.[a-z.]+\\.tech)`",
	)
	field     = regexp.MustCompile("`(spec(?:\\.[A-Za-z]+)+)`")
	helmValue = regexp.MustCompile("`([A-Za-z]+)\\.enabled`")
	guide     = regexp.MustCompile(`https://khoist\.devantler\.tech(/[a-z/-]*)(?:#([a-z-]+))?`)
	protocols = regexp.MustCompile(`leads to: ([^.]+)\. `)
	quoted    = regexp.MustCompile("`([^`]+)`")
	heading   = regexp.MustCompile(`(?m)^## (.+)$`)
)

// read returns a repository file.
func read(t *testing.T, path string) string {
	t.Helper()
	content, err := fs.ReadFile(os.DirFS(root), path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// found returns every match in the skill, and fails when there is none left to check.
func found(t *testing.T, pattern *regexp.Regexp) [][]string {
	t.Helper()
	matches := pattern.FindAllStringSubmatch(read(t, "skills/khoist/SKILL.md"), -1)
	if len(matches) == 0 {
		t.Fatalf("the skill has nothing that matches %s", pattern)
	}
	return matches
}

// definition returns the delivered CRD.
func definition(t *testing.T) apiextensionsv1.CustomResourceDefinition {
	t.Helper()
	var crdObject apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(crd.DataProductSchema(), &crdObject); err != nil {
		t.Fatal(err)
	}
	return crdObject
}

// TestDescriptionsAreAccepted runs the skill's examples through the check that it teaches.
// The first is a complete product. The others are parts that a second product adds to it.
func TestDescriptionsAreAccepted(t *testing.T) {
	blocks := found(t, yamlBlock)
	first := strings.ReplaceAll("\n"+blocks[0][1], "\n    ", "\n") // it is indented in a list
	sources := []io.Reader{strings.NewReader(first)}
	for _, block := range blocks[1:] {
		var product unstructured.Unstructured
		var part map[string]any
		if err := yaml.Unmarshal([]byte(first), &product.Object); err != nil {
			t.Fatal(err)
		}
		if err := yaml.UnmarshalStrict([]byte(block[1]), &part); err != nil {
			t.Fatal(err)
		}
		added, _, err := unstructured.NestedMap(part, "spec")
		if err != nil {
			t.Fatal(err)
		}
		product.SetName("second-product")
		added["id"] = "https://products.example.com/second"
		for key, value := range added {
			if err := unstructured.SetNestedField(product.Object, value, "spec", key); err != nil {
				t.Fatal(err)
			}
		}
		encoded, err := yaml.Marshal(product.Object)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, strings.NewReader(string(encoded)))
	}
	report := preflight.CheckFiles(t.Context(), sources, "")
	if !report.Valid || !report.Complete || report.Products != len(blocks) {
		t.Errorf("the examples are not accepted: %+v", report)
	}
}

func TestCommandsExist(t *testing.T) {
	for _, match := range found(t, command) {
		source := read(t, "cmd/"+match[2]+"/main.go")
		if !strings.Contains(source, `"`+match[1]+`"`) {
			t.Errorf("%s does not read %s", match[2], match[1])
		}
		for _, name := range option.FindAllStringSubmatch(match[3], -1) {
			if !strings.Contains(source, `"`+name[1]+`"`) {
				t.Errorf("%s has no option --%s", match[2], name[1])
			}
		}
	}
	// The options in the text belong to product-check.
	source := read(t, "cmd/product-check/main.go")
	for _, match := range found(t, shown) {
		for _, name := range option.FindAllStringSubmatch(match[1], -1) {
			if !strings.Contains(source, `"`+name[1]+`"`) {
				t.Errorf("product-check has no option --%s", name[1])
			}
		}
	}
}

func TestResourcesAndFieldsExist(t *testing.T) {
	names := definition(t)
	for _, match := range found(t, resource) {
		if name := match[1] + match[2]; name != names.Spec.Names.Singular && name != names.Name {
			t.Errorf("KHoist has no resource %q", name)
		}
	}
	for _, match := range found(t, field) {
		schema := *names.Spec.Versions[0].Schema.OpenAPIV3Schema
		for name := range strings.SplitSeq(match[1], ".") {
			next, ok := schema.Properties[name]
			if !ok {
				t.Errorf("a DataProduct has no field %s", match[1])
				break
			}
			schema = next
		}
	}
	var offered, listed []string
	outputs := names.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties["outputs"]
	for _, value := range outputs.Items.Schema.Properties["protocol"].Enum {
		offered = append(offered, strings.Trim(string(value.Raw), `"`))
	}
	for _, name := range quoted.FindAllStringSubmatch(found(t, protocols)[0][1], -1) {
		listed = append(listed, name[1])
	}
	slices.Sort(offered)
	slices.Sort(listed)
	if !slices.Equal(offered, listed) {
		t.Errorf("the skill lists the protocols %v, and KHoist has %v", listed, offered)
	}
}

func TestReasonsAndHelmValuesExist(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(root, "internal/controller/*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var controller strings.Builder
	for _, file := range files {
		if !strings.HasSuffix(file, "_test.go") {
			controller.WriteString(read(t, "internal/controller/"+filepath.Base(file)))
		}
	}
	for _, match := range found(t, reason) {
		if !strings.Contains(controller.String(), `"`+match[1]+`"`) {
			t.Errorf("the controller never reports %s", match[1])
		}
	}
	var values map[string]any
	if err := yaml.Unmarshal(
		[]byte(read(t, "charts/data-product-controller/values.yaml")),
		&values,
	); err != nil {
		t.Fatal(err)
	}
	for _, match := range found(t, helmValue) {
		if group, ok := values[match[1]].(map[string]any); !ok || group["enabled"] == nil {
			t.Errorf("the chart has no value %s.enabled", match[1])
		}
	}
}

func TestGuidesExist(t *testing.T) {
	const pages = "website/src/content/docs"
	for _, match := range found(t, guide) {
		page := strings.Trim(match[1], "/")
		if page == "" {
			continue
		}
		content := read(t, pages+"/"+page+".md")
		if match[2] == "" {
			continue
		}
		anchors := map[string]bool{}
		for _, title := range heading.FindAllStringSubmatch(content, -1) {
			anchors[strings.ReplaceAll(strings.ToLower(title[1]), " ", "-")] = true
		}
		if !anchors[match[2]] {
			t.Errorf("%s has no section %q", page, match[2])
		}
	}
}
