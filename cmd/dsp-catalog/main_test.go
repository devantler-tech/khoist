package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devantler-tech/khoist/internal/dataspace"
)

const (
	sampleCatalog  = "../../docs/examples/dsp-catalog/catalog.json"
	sampleBindings = "../../docs/examples/dsp-catalog/bindings.json"
)

func TestCommandExportsRealFiles(t *testing.T) {
	var out bytes.Buffer
	if err := run(
		[]string{"--catalog", sampleCatalog, "--bindings", sampleBindings},
		&out,
	); err != nil {
		t.Fatalf("real-file export failed: %v", err)
	}
	catalog, err := os.ReadFile(sampleCatalog)
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := os.ReadFile(sampleBindings)
	if err != nil {
		t.Fatal(err)
	}
	want, err := dataspace.Export(bytes.NewReader(catalog), bytes.NewReader(bindings))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), want) {
		t.Fatalf("export = %q, want %q", out.Bytes(), want)
	}
}

// TestCommandErrorsWriteNoOutput prevents failed commands from publishing data or input values.
func TestCommandErrorsWriteNoOutput(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"secret":"do-not-disclose"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{},
		{"--catalog", bad},
		{"--catalog", dir, "--bindings", bad},
		{"--catalog", sampleCatalog, "--bindings", bad},
		{"--catalog", "missing", "--bindings", bad},
		{"--catalog", bad, "--bindings", bad, "extra"},
	} {
		var out bytes.Buffer
		err := run(args, &out)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "do-not-disclose") {
			t.Fatalf("bad invocation emitted output or leaked value: %v, %s", err, &out)
		}
	}
}

// TestCommandNamesUnreadableInput identifies the option without exposing its path.
func TestCommandNamesUnreadableInput(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "private-missing.json")
	for _, tc := range []struct {
		name     string
		catalog  string
		bindings string
		want     string
	}{
		{
			name:     "missing catalog",
			catalog:  missing,
			bindings: sampleBindings,
			want:     "--catalog: open input: unable to read file",
		},
		{
			name:     "catalog directory",
			catalog:  dir,
			bindings: sampleBindings,
			want:     "--catalog: open input: provide a readable regular file",
		},
		{
			name:     "missing bindings",
			catalog:  sampleCatalog,
			bindings: missing,
			want:     "--bindings: open input: unable to read file",
		},
		{
			name:     "bindings directory",
			catalog:  sampleCatalog,
			bindings: dir,
			want:     "--bindings: open input: provide a readable regular file",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := run([]string{"--catalog", tc.catalog, "--bindings", tc.bindings}, &out)
			if err == nil || err.Error() != tc.want {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
			if out.Len() != 0 {
				t.Errorf("failed command wrote %d bytes to stdout", out.Len())
			}
		})
	}
}

// TestCommandHelpAndFlagHandling verifies help and the errors for malformed invocations.
func TestCommandHelpAndFlagHandling(t *testing.T) {
	for _, flagArg := range []string{"-h", "--help"} {
		var out bytes.Buffer
		if err := run([]string{flagArg}, &out); err != nil {
			t.Fatalf("flag %q returned unexpected error: %v", flagArg, err)
		}
		got := out.String()
		if !strings.Contains(got, "-catalog") || !strings.Contains(got, "-bindings") {
			t.Fatalf("flag %q did not list catalog and bindings flags: %q", flagArg, got)
		}
	}
	const usage = "usage: dsp-catalog --catalog FILE --bindings FILE"
	const unknown = "flag provided but not defined: -catalog-path\n" + usage
	const catalogFile = "--catalog requires a file\n" + usage
	const bindingsFile = "--bindings requires a file\n" + usage
	missing := filepath.Join(t.TempDir(), "missing.json")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{args: nil, want: "--catalog and --bindings required\n" + usage},
		{args: []string{"--bindings", missing}, want: "--catalog required\n" + usage},
		{args: []string{"--catalog", sampleCatalog}, want: "--bindings required\n" + usage},
		{args: []string{"--catalog-path", "catalog.json"}, want: unknown},
		{args: []string{"--catalog", missing, "--bindings", missing, "--catalog-path=PRIVATE_VALUE"}, want: unknown},
		{args: []string{"---catalog-path=PRIVATE_VALUE"}, want: usage},
		{args: []string{"--catalog"}, want: catalogFile},
		{args: []string{"--bindings"}, want: bindingsFile},
		{args: []string{"--bindings", missing, "--catalog"}, want: catalogFile},
		{args: []string{"--catalog", missing, "--bindings"}, want: bindingsFile},
		{args: []string{"--catalog", "-h", "--bindings", missing}, want: "--catalog: open input: unable to read file"},
		{args: []string{"--catalog", sampleCatalog, "--bindings", sampleBindings, "extra"}, want: usage},
	} {
		var out bytes.Buffer
		err := run(tc.args, &out)
		if err == nil || err.Error() != tc.want || out.Len() != 0 {
			t.Errorf("args %q: err=%v out=%q", tc.args, err, &out)
		}
	}
}
