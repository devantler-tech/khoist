// Validate the captured DSP 2025-1 JSON entities using only pinned resources.
package edc_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	fixtures = "schemas"
	base     = "https://w3id.org/dspace/2025/1/"
)

var messages = map[string]string{
	"consumer/catalog-request":     "catalog/catalog-request-message",
	"consumer/catalog":             "catalog/catalog",
	"consumer/negotiation-request": "negotiation/contract-request-message",
	"consumer/negotiation-ack":     "negotiation/contract-negotiation",
	"provider/agreement":           "negotiation/contract-agreement-message",
	"consumer/verification":        "negotiation/contract-agreement-verification-message",
	"provider/finalization":        "negotiation/contract-negotiation-event-message",
	"consumer/transfer-request":    "transfer/transfer-request-message",
	"consumer/transfer-ack":        "transfer/transfer-process",
	"provider/start":               "transfer/transfer-start-message",
	"consumer/completion":          "transfer/transfer-completion-message",
}

type offline struct{}

// Load blocks all unregistered references, including file URLs.
func (offline) Load(string) (any, error) {
	return nil, errors.New("schema outside pinned DSP profile")
}

// TestDSPWire runs after both containers stop. The caller requires the schema receipt.
func TestDSPWire(t *testing.T) {
	work := os.Getenv("EDC_WIRE_WORK")
	if work == "" {
		t.Skip("run tests/source/edc-import.sh to capture the DSP exchange")
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	var output bytes.Buffer
	if err := verify(root, &output); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("schemas.json", output.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// resource reads only the named JSON entries. No TCK classes are needed.
func resource(work *os.Root, name string) ([]byte, error) {
	group, _, entry := strings.Cut(name, "/")
	if !entry {
		return fs.ReadFile(os.DirFS("../../../internal/dataspace/testdata/dsp-2025-1-err2"), name)
	}
	module := map[string]string{"catalog": "catalog", "negotiation": "contract-negotiation", "transfer": "transfer-process"}[group]
	archive, err := zip.OpenReader(
		filepath.Join(work.Name(), "libraries", "dsp-"+module+"-1.0.3.jar"),
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = archive.Close() }()
	file, err := archive.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(io.LimitReader(file, 65536))
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// verify uses the original body for both the hash and the schema check.
func verify(work *os.Root, output io.Writer) error {
	lock, err := os.ReadFile(filepath.Join(fixtures, "checksums.sha256"))
	if err != nil {
		return err
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(offline{})
	for line := range strings.Lines(string(lock)) {
		want, name, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "  ")
		if !ok {
			return errors.New("invalid schema manifest")
		}
		b, err := resource(work, name)
		if err != nil {
			return err
		}
		if digest(b) != want {
			return fmt.Errorf("schema digest mismatch for %s", name)
		}
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			return err
		}
		id, ok := doc["$id"].(string)
		if !ok || !strings.HasPrefix(id, base) {
			return fmt.Errorf("invalid schema ID in %s", name)
		}
		if err := c.AddResource(id, doc); err != nil {
			return err
		}
	}
	bodies := map[string]string{}
	for path, name := range messages {
		schema, err := c.Compile(base + name + "-schema.json")
		if err != nil {
			return err
		}
		b, err := readBody(work, "wire/"+path+".json")
		if err != nil {
			return err
		}
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			return fmt.Errorf("invalid JSON in %s", path)
		}
		if err := schema.Validate(doc); err != nil {
			return fmt.Errorf("%s failed %s: %w", path, name, err)
		}
		// A permissive or disconnected validator must fail this run.
		delete(doc, "@context")
		if schema.Validate(doc) == nil {
			return fmt.Errorf("%s accepted a missing context", name)
		}
		bodies[path] = digest(b)
	}
	return json.NewEncoder(output).Encode(map[string]any{
		"protocol":             "DSP 2025-1",
		"schemaManifestSha256": digest(lock),
		"validatedBodySha256":  bodies,
		"scope":                "Catalog, initial request and acknowledgment, agreement, verification, finalization, transfer request and acknowledgment, start and completion.",
		"excluded":             "Other protocol branches, error schemas, identity federation and production data planes.",
	})
}

func readBody(work *os.Root, path string) ([]byte, error) {
	info, err := work.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 2<<20 {
		return nil, fmt.Errorf("invalid body file %s", path)
	}
	return work.ReadFile(path)
}
