package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validManifest = `{"apiVersion":"data.devantler.tech/v1alpha1","kind":"DataProduct","metadata":{"name":"harbour","namespace":"products"},"spec":{"id":"urn:example:harbour","name":"Harbour","description":"Public observations","version":"v1.0.0","owner":{"name":"Example team"},"outputs":[{"name":"observations","protocol":"OpenAPI","url":"https://api.example.test/observations","contractUrl":"https://api.example.test/openapi.json"}]}}`

func TestFileArgumentErrors(t *testing.T) {
	const private = "private.yaml"
	var many []string
	for range 33 {
		many = append(many, "--file", private)
	}
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{nil, "provide at least one --file"},
		{many, "provide at most 32 files"},
		{[]string{private}, "put --file before each file"},
	} {
		var out bytes.Buffer
		code, err := run(t.Context(), tc.args, "true", &out)
		if code != 1 || out.Len() != 0 || err == nil ||
			!strings.HasPrefix(
				err.Error(),
				tc.message+"\nusage: ",
			) || strings.Contains(err.Error(), private) {
			t.Fatalf(
				"expected %q and usage only, got code=%d stdout=%q err=%v",
				tc.message,
				code,
				out.String(),
				err,
			)
		}
	}
}

func TestHelpWorksWithAnyPreflightSetting(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	for _, setting := range []struct{ name, value string }{
		{name: "unset"},
		{name: "disabled", value: "false"},
		{name: "enabled", value: "true"},
	} {
		for _, help := range []string{"-h", "--help"} {
			t.Run(setting.name+"/"+help, func(t *testing.T) {
				for _, args := range [][]string{{help}, {"--file", missing, help}} {
					var out bytes.Buffer
					code, err := run(t.Context(), args, setting.value, &out)
					usage := out.String()
					if code != 0 || err != nil || !strings.Contains(usage, "product-check") ||
						!strings.Contains(usage, "-file") {
						t.Errorf("help for %q: code=%d error=%v output=%q", args, code, err, usage)
					}
				}
			})
		}
	}
}

func TestHelpFlagCanBeAFileValue(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("-h", []byte(validManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code, err := run(t.Context(), []string{"--file", "-h"}, "true", &out)
	if code != 0 || err != nil || !strings.Contains(out.String(), "Validated 1 product(s)") {
		t.Fatalf("file named -h: code=%d error=%v output=%q", code, err, out.String())
	}
}

func TestUnknownFlagFailsWithoutOutput(t *testing.T) {
	const want = "flag provided but not defined: -fiel\n" +
		"usage: product-check --file FILE [--file FILE ...] [--namespace NAMESPACE] " +
		"[--report-version v1|v2] [--profile compatibility|api-only] [--format text|json]"
	for _, args := range [][]string{{"--fiel", "product.yaml"}, {"--fiel=PRIVATE_VALUE"}} {
		var out bytes.Buffer
		code, err := run(t.Context(), args, "true", &out)
		if code != 1 || err == nil || err.Error() != want || out.Len() != 0 {
			t.Errorf("unknown flag %q: code=%d error=%v output=%q", args, code, err, out.String())
		}
	}
}

func TestDisabledReadsNoSelectedFile(t *testing.T) {
	for _, setting := range []string{"", "false", "invalid"} {
		t.Run(setting, func(t *testing.T) {
			var out bytes.Buffer
			code, err := run(
				context.Background(),
				[]string{"--file", "/missing-file"},
				setting,
				&out,
			)
			if err == nil || code == 0 || out.Len() != 0 {
				t.Fatalf("disabled command wrote output: code=%d error=%v", code, err)
			}
			if setting != "invalid" &&
				!strings.Contains(err.Error(), "publisher preflight is disabled") {
				t.Fatalf("input was read before flag evaluation: %v", err)
			}
		})
	}
}

func writeManifest(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "product.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEnabledCommandAndExitSemantics(t *testing.T) {
	path := writeManifest(t, validManifest)
	var out bytes.Buffer
	code, err := run(
		context.Background(),
		[]string{"--file", path, "--format", "json"},
		"true",
		&out,
	)
	if err != nil || code != 0 {
		t.Fatalf("valid command failed: %d %v %s", code, err, out.String())
	}
	var report struct {
		APIVersion      string
		Valid, Complete bool
		Descriptors     []json.RawMessage
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.APIVersion != "data-product-preflight/v1" || !report.Valid || !report.Complete ||
		len(report.Descriptors) != 1 {
		t.Fatalf("invalid report: %s", out.String())
	}
	out.Reset()
	code, err = run(context.Background(), []string{"--file", path}, "true", &out)
	if err != nil || code != 0 || !strings.Contains(out.String(), "1 product") ||
		!strings.Contains(out.String(), "declarations") {
		t.Fatalf("text result: %d %v %s", code, err, out.String())
	}
}

func TestInvalidReportIsSanitizedAndFails(t *testing.T) {
	path := writeManifest(
		t,
		strings.Replace(
			validManifest,
			"\"spec\":{",
			"\"spec\":{\"PRIVATE_VALUE\":\"private secret\",",
			1,
		),
	)
	var out bytes.Buffer
	code, err := run(
		context.Background(),
		[]string{"--file", path, "--format", "json"},
		"true",
		&out,
	)
	if code != 1 || err != nil {
		t.Fatalf("invalid declaration exit: %d %v", code, err)
	}
	if strings.Contains(out.String(), "PRIVATE_VALUE") ||
		strings.Contains(out.String(), "private secret") ||
		strings.Contains(out.String(), "\"descriptors\"") {
		t.Fatalf("report leaked rejected content: %s", out.String())
	}
	if !strings.Contains(out.String(), "UnknownField") {
		t.Fatalf("missing bounded finding: %s", out.String())
	}
}

func TestUnresolvedBundleHasDistinctExit(t *testing.T) {
	path := writeManifest(t, strings.Replace(
		validManifest,
		"\"outputs\":[",
		"\"inputs\":[{\"name\":\"upstream\",\"productRef\":{\"name\":\"absent\",\"output\":\"records\"}}],\"outputs\":[",
		1,
	))
	var out bytes.Buffer
	code, err := run(
		context.Background(),
		[]string{"--file", path, "--format", "json"},
		"true",
		&out,
	)
	if code != 2 || err != nil || !strings.Contains(out.String(), "ProducerUnresolved") ||
		strings.Contains(out.String(), "\"descriptors\"") {
		t.Fatalf("missing producer treated as complete: %d %v %s", code, err, out.String())
	}
}

func TestFileAndUsageErrorsAreBounded(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"--file", t.TempDir()},
		{"--file", "https://example.test/product"},
		{"--file", "PRIVATE_PATH"},
		{"--file", "missing", "--format", "bad"},
		{"--unexpected", "PRIVATE_VALUE"},
		{"--/tmp/PRIVATE_PATH"},
		{"--fiel\nPRIVATE_FLAG"},
	} {
		var out bytes.Buffer
		code, err := run(context.Background(), args, "true", &out)
		if err == nil || code != 1 || out.Len() != 0 || strings.Contains(err.Error(), "PRIVATE_") {
			t.Fatalf("unsafe usage error: %d %v", code, err)
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write(b []byte) (int, error) { return len(b) - 1, nil }

func TestIncompleteReportWriteFails(t *testing.T) {
	path := writeManifest(t, validManifest)
	code, err := run(context.Background(), []string{"--file", path}, "true", shortWriter{})
	if code != 1 || err == nil {
		t.Fatalf("partial report was treated as success: %d %v", code, err)
	}
}

const invalidAdmissionManifest = "apiVersion: data.devantler.tech/v1alpha1\n" +
	"kind: DataProduct\n" +
	"metadata:\n" +
	"  name: harbour\n" +
	"  namespace: products\n" +
	"spec:\n" +
	"  id: urn:example:harbour\n" +
	"  name: Harbour\n" +
	"  version: 2.1.0\n" +
	"  owner:\n" +
	"    name: Example team\n" +
	"  outputs:\n" +
	"    - name: observations\n" +
	"      protocol: rejected-protocol\n" +
	"      url: http://private.example.test/observations\n"

func TestDefaultTextExplainsAdmissionFindings(t *testing.T) {
	for _, version := range []string{"2.1.0", "3.4"} {
		t.Run(version, func(t *testing.T) {
			manifest := strings.Replace(invalidAdmissionManifest, "2.1.0", version, 1)
			path := writeManifest(t, manifest)
			var out bytes.Buffer
			code, err := run(context.Background(), []string{"--file", path}, "true", &out)
			if code != 1 || err != nil {
				t.Fatalf("invalid declaration exit: %d %v", code, err)
			}
			result := out.String()
			for _, want := range []string{
				"line 9 column 3 InvalidField /spec/version: Use a version such as v1.2.3.",
				"line 14 column 7 InvalidField /spec/outputs/0/protocol: Choose OpenAPI, AsyncAPI, GraphQL, DCAT or ArrowFlight.",
				"line 15 column 7 InvalidField /spec/outputs/0/url: Use an HTTPS URL.",
				"line 13 column 7 RequiredField /spec/outputs/0/contractUrl: Provide this required field.",
			} {
				if !strings.Contains(result, want) {
					t.Errorf("missing %q in %s", want, result)
				}
			}
			for _, rejected := range []string{version, "rejected-protocol", "private.example.test", path} {
				if strings.Contains(result, rejected) {
					t.Errorf("the text report exposed a rejected value or local path")
				}
			}
		})
	}
}

func TestWrongTypeKeepsExistingJSONReports(t *testing.T) {
	manifest := strings.Replace(invalidAdmissionManifest, "2.1.0", "3.4", 1)
	path := writeManifest(t, manifest)
	for _, version := range []string{"v1", "v2"} {
		t.Run(version, func(t *testing.T) {
			var out bytes.Buffer
			args := []string{"--file", path, "--format", "json", "--report-version", version}
			code, err := run(context.Background(), args, "true", &out)
			if code != 1 || err != nil {
				t.Fatalf("invalid declaration exit: %d %v", code, err)
			}
			var report struct {
				APIVersion  string
				Diagnostics []struct {
					Code     string
					Path     string
					Document int
				}
			}
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if report.APIVersion != "data-product-preflight/"+version ||
				len(report.Diagnostics) != 1 {
				t.Fatalf("unexpected report: %s", out.String())
			}
			got := report.Diagnostics[0]
			if got.Code != "AdmissionInvalid" || got.Path != "" || got.Document != 1 {
				t.Fatalf("wrong-type JSON finding changed: %+v", got)
			}
		})
	}
}

func TestInvalidOptionValueNamesOption(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "format",
			args: []string{"--file", "/missing-private-file", "--format", "PRIVATE_FORMAT"},
			want: "--format must be text or json",
		},
		{
			name: "profile",
			args: []string{"--file", "/missing-private-file", "--profile", "PRIVATE_PROFILE"},
			want: "--profile must be compatibility or api-only",
		},
		{
			name: "report-version",
			args: []string{
				"--file",
				"/missing-private-file",
				"--report-version",
				"PRIVATE_VERSION",
			},
			want: "--report-version must be v1 or v2",
		},
	}

	const usage = "usage: product-check --file FILE [--file FILE ...] [--namespace NAMESPACE] " +
		"[--report-version v1|v2] [--profile compatibility|api-only] [--format text|json]"

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer

			code, err := run(t.Context(), tt.args, "true", &out)

			if code != 1 || err == nil {
				t.Fatalf("expected exit code 1 and an error, got code=%d error=%v", code, err)
			}

			if !strings.HasPrefix(err.Error(), tt.want+"\n"+usage) {
				t.Errorf("unexpected error message: %q", err.Error())
			}

			if strings.Contains(err.Error(), "PRIVATE_") {
				t.Errorf("error exposed private input: %q", err.Error())
			}

			if out.Len() != 0 {
				t.Errorf("unexpected output: %q", out.String())
			}
		})
	}
}
