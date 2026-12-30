package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCommandGateAndRealFiles proves default-off behavior precedes file access.
func TestCommandGateAndRealFiles(t *testing.T) {
	// OpenFeature registration is process-wide; exercise these sequentially.
	for _, setting := range []string{"", "false", "invalid", " true "} {
		var out bytes.Buffer
		err := run(
			[]string{"--catalog", "does-not-exist", "--bindings", "does-not-exist"},
			setting,
			&out,
		)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "open input") {
			t.Fatalf("setting %q accessed input or emitted output: %v", setting, err)
		}
	}
	var out bytes.Buffer
	err := run(
		[]string{
			"--catalog",
			"../../docs/examples/dsp-catalog/catalog.json",
			"--bindings",
			"../../docs/examples/dsp-catalog/bindings.json",
		},
		"true",
		&out,
	)
	if err != nil || !strings.Contains(out.String(), `"participantId":"urn:example:provider"`) {
		t.Fatalf("enabled real-file command failed: %v, %s", err, &out)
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
		{"--catalog", "../../docs/examples/dsp-catalog/catalog.json", "--bindings", bad},
		{"--catalog", "missing", "--bindings", bad},
		{"--catalog", bad, "--bindings", bad, "extra"},
	} {
		var out bytes.Buffer
		err := run(args, "true", &out)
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
			bindings: "../../docs/examples/dsp-catalog/bindings.json",
			want:     "--catalog: open input: unable to read file",
		},
		{
			name:     "catalog directory",
			catalog:  dir,
			bindings: "../../docs/examples/dsp-catalog/bindings.json",
			want:     "--catalog: open input: provide a readable regular file",
		},
		{
			name:     "missing bindings",
			catalog:  "../../docs/examples/dsp-catalog/catalog.json",
			bindings: missing,
			want:     "--bindings: open input: unable to read file",
		},
		{
			name:     "bindings directory",
			catalog:  "../../docs/examples/dsp-catalog/catalog.json",
			bindings: dir,
			want:     "--bindings: open input: provide a readable regular file",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := run([]string{"--catalog", tc.catalog, "--bindings", tc.bindings}, "true", &out)
			if err == nil || err.Error() != tc.want {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
			if out.Len() != 0 {
				t.Errorf("failed command wrote %d bytes to stdout", out.Len())
			}
		})
	}
}

// TestCommandHelpAndFlagHandling verifies help works regardless of export opt-in while preserving errors.
func TestCommandHelpAndFlagHandling(t *testing.T) {
	for _, setting := range []string{"", "false", "true", "invalid"} {
		for _, flagArg := range []string{"-h", "--help"} {
			var out bytes.Buffer
			err := run([]string{flagArg}, setting, &out)
			if err != nil {
				t.Fatalf("setting %q flag %q returned unexpected error: %v", setting, flagArg, err)
			}
			got := out.String()
			if !strings.Contains(got, "-catalog") || !strings.Contains(got, "-bindings") {
				t.Fatalf(
					"setting %q flag %q did not list catalog and bindings flags: %q",
					setting,
					flagArg,
					got,
				)
			}
		}
	}
	const usage = "usage: dsp-catalog --catalog FILE --bindings FILE"
	const unknown = "flag provided but not defined: -catalog-path\n" + usage
	const catalogFile = "--catalog requires a file\n" + usage
	const bindingsFile = "--bindings requires a file\n" + usage
	missing := filepath.Join(t.TempDir(), "missing.json")
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{
			name: "missing both",
			args: nil,
			want: "--catalog and --bindings required\n" + usage,
		},
		{
			name: "missing catalog",
			args: []string{"--bindings", missing},
			want: "--catalog required\n" + usage,
		},
		{
			name: "missing bindings",
			args: []string{"--catalog", "../../docs/examples/dsp-catalog/catalog.json"},
			want: "--bindings required\n" + usage,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			err := run(tc.args, "true", &out)
			if err == nil || err.Error() != tc.want {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
			if out.Len() != 0 {
				t.Errorf("failed command wrote %d bytes to stdout", out.Len())
			}
		})
	}
	for _, setting := range []string{"", "false", "true", "invalid"} {
		for _, tc := range []struct {
			args []string
			want string
		}{
			{args: []string{"--catalog-path", "catalog.json"}, want: unknown},
			{args: []string{"--catalog", missing, "--bindings", missing, "--catalog-path=PRIVATE_VALUE"}, want: unknown},
			{args: []string{"---catalog-path=PRIVATE_VALUE"}, want: usage},
			{args: []string{"--catalog"}, want: catalogFile},
			{args: []string{"--bindings"}, want: bindingsFile},
			{args: []string{"--bindings", missing, "--catalog"}, want: catalogFile},
			{args: []string{"--catalog", missing, "--bindings"}, want: bindingsFile},
		} {
			var out bytes.Buffer
			err := run(tc.args, setting, &out)
			if err == nil || err.Error() != tc.want || out.Len() != 0 {
				t.Errorf("setting %q args %q: err=%v out=%q", setting, tc.args, err, &out)
			}
		}
	}
	for _, setting := range []string{"", "false"} {
		for _, args := range [][]string{
			{"--catalog", "does-not-exist", "--bindings", "does-not-exist"},
			{"--catalog", "-h", "--bindings", "does-not-exist"},
		} {
			var out bytes.Buffer
			err := run(args, setting, &out)
			if err == nil || out.Len() != 0 || !strings.Contains(err.Error(), "disabled") {
				t.Fatalf(
					"setting %q args %v did not require opt-in: err=%v out=%q",
					setting,
					args,
					err,
					&out,
				)
			}
		}
	}
}
