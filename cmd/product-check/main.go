// The product-check command validates publisher-selected declarations offline.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/devantler-tech/khoist/internal/preflight"
	"github.com/devantler-tech/khoist/pkg/featureflag"
)

var optionName = regexp.MustCompile(`^-[A-Za-z][A-Za-z0-9-]{0,62}$`)

// main reports command errors to stderr and exits with the offline validation result.
func main() {
	code, err := run(
		context.Background(),
		os.Args[1:],
		os.Getenv("PUBLISHER_PREFLIGHT_ENABLED"),
		os.Stdout,
	)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

// run displays help on request and requires publisher preflight before opening inputs.
func run(ctx context.Context, args []string, setting string, out io.Writer) (int, error) {
	if setting != "" && setting != "true" && setting != "false" {
		return 1, errors.New("PUBLISHER_PREFLIGHT_ENABLED must be true or false")
	}

	flags := flag.NewFlagSet("product-check", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var fileArgs selectedFiles
	flags.Var(&fileArgs, "file", "Selected local YAML or JSON file; repeat for a bundle")
	version := flags.String("report-version", "v1", "v1 or v2 report")
	profile := flags.String("profile", "compatibility", "compatibility or api-only publication")
	namespace := flags.String("namespace", "", "Namespace for documents that omit it")
	format := flags.String("format", "text", "text or json")

	parseErr := flags.Parse(args)
	if errors.Is(parseErr, flag.ErrHelp) {
		flags.SetOutput(out)
		flags.Usage()
		return 0, nil
	}

	client, err := featureflag.NewClient("publisher-preflight",
		featureflag.NewProvider(map[string]bool{"publisher-preflight": setting == "true"}))
	if err != nil {
		return 1, errors.New("unable to configure publisher preflight")
	}
	if !featureflag.Enabled(ctx, client, "publisher-preflight") {
		return 1, errors.New(
			"publisher preflight is disabled; set PUBLISHER_PREFLIGHT_ENABLED=true to opt in",
		)
	}

	const usage = "usage: product-check --file FILE [--file FILE ...] [--namespace NAMESPACE] " +
		"[--report-version v1|v2] [--profile compatibility|api-only] [--format text|json]"
	if fileArgs.tooMany {
		return 1, fmt.Errorf("provide at most 32 files\n%s", usage)
	}
	files := fileArgs.paths
	if parseErr != nil {
		// Other parse errors can contain input values. Include only a plain option name.
		name, unknown := strings.CutPrefix(parseErr.Error(), "flag provided but not defined: ")
		if unknown && optionName.MatchString(name) {
			return 1, fmt.Errorf("flag provided but not defined: %s\n%s", name, usage)
		}
		return 1, errors.New(usage)
	}
	if *format != "text" && *format != "json" {
		return 1, fmt.Errorf("--format must be text or json\n%s", usage)
	}
	if *profile != "compatibility" && *profile != "api-only" {
		return 1, fmt.Errorf("--profile must be compatibility or api-only\n%s", usage)
	}
	if *version != "v1" && *version != "v2" {
		return 1, fmt.Errorf("--report-version must be v1 or v2\n%s", usage)
	}
	switch {
	case flags.NArg() != 0:
		return 1, fmt.Errorf("put --file before each file\n%s", usage)
	case len(files) == 0:
		return 1, fmt.Errorf("provide at least one --file\n%s", usage)
	}
	inputs := make([]io.Reader, 0, len(files))
	selected := make([]*selectedInput, 0, len(files))
	for _, file := range files {
		input := &selectedInput{path: file}
		selected = append(selected, input)
		inputs = append(inputs, input)
	}
	defer func() {
		for _, input := range selected {
			input.close()
		}
	}()
	var report preflight.Report
	var encodedReport any
	var diagnostics []preflight.BundleDiagnostic
	var omitted int
	checkFiles, checkBundle := preflight.CheckFiles, preflight.CheckBundle
	if *profile == "api-only" {
		checkFiles, checkBundle = preflight.CheckAPIOnlyFiles, preflight.CheckAPIOnlyBundle
	}
	switch {
	case *version == "v2":
		bundle := checkBundle(ctx, inputs, *namespace)
		diagnostics, omitted = bundle.Diagnostics, bundle.DiagnosticCounts.Omitted
		encodedReport = bundle
		report.Valid = bundle.Valid
		report.Complete = bundle.Complete
		report.Products = bundle.Products
		report.RequiredFeatures = bundle.RequiredFeatures
	case *format == "text":
		report = preflight.CheckTextFiles(ctx, inputs, *namespace, *profile == "api-only")
		diagnostics, omitted = report.LocatedDiagnostics()
	default:
		report = checkFiles(ctx, inputs, *namespace)
		encodedReport = report
	}
	for i, input := range selected {
		if input.failed {
			return 1, fmt.Errorf("source %d: select a readable regular local file", i+1)
		}
	}
	var result []byte
	if *format == "json" {
		result, err = json.Marshal(encodedReport)
		if err != nil {
			return 1, errors.New("unable to encode preflight report")
		}
		result = append(result, '\n')
	} else {
		var text strings.Builder
		if report.Valid && report.Complete {
			_, _ = text.WriteString("Validated " + strconv.Itoa(report.Products) +
				" product(s): declarations only; live readiness and access remain unverified.\n")
		} else {
			_, _ = text.WriteString(
				"Preflight is incomplete for " + strconv.Itoa(report.Products) + " product(s).\n",
			)
		}
		for _, finding := range diagnostics {
			_, _ = fmt.Fprintf(
				&text,
				"source %d document %d line %d column %d %s %s: %s\n",
				finding.Source, finding.Document, finding.Line, finding.Column,
				finding.Code, finding.Path, textDiagnosticMessage(finding),
			)
		}
		if omitted > 0 {
			_, _ = fmt.Fprintf(&text, "%d additional finding(s) omitted.\n", omitted)
		}
		if len(report.RequiredFeatures) != 0 {
			_, _ = text.WriteString(
				"Required operational features: " + strings.Join(
					report.RequiredFeatures,
					", ",
				) + "\n",
			)
		}
		result = []byte(text.String())
	}
	if written, err := out.Write(result); err != nil || written != len(result) {
		return 1, errors.New("unable to write preflight report")
	}
	if !report.Valid {
		return 1, nil
	}
	if !report.Complete {
		return 2, nil
	}
	return 0, nil
}

// textDiagnosticMessage adds fixed corrections for a few schema errors.
// The only inputs are public finding codes and schema-known paths.
func textDiagnosticMessage(finding preflight.BundleDiagnostic) string {
	if finding.Code != "InvalidField" {
		return finding.Message
	}
	switch finding.Path {
	case "/spec/version":
		return "Use a version such as v1.2.3."
	case "/spec/owner/url", "/spec/documentationUrl":
		return "Use an HTTPS URL."
	}
	if output, ok := strings.CutPrefix(finding.Path, "/spec/outputs/"); ok {
		_, field, _ := strings.Cut(output, "/")
		switch field {
		case "protocol":
			return "Choose OpenAPI, AsyncAPI, GraphQL, DCAT or ArrowFlight."
		case "url", "contractUrl":
			return "Use an HTTPS URL."
		}
	}
	return finding.Message
}

type selectedFiles struct {
	paths   []string
	tooMany bool
}

// String leaves the repeatable file flag's default empty without publishing selected paths.
func (f *selectedFiles) String() string { return "" }

// Set retains each explicit selection and rejects attempts to exceed the shared file limit.
func (f *selectedFiles) Set(value string) error {
	if len(f.paths) >= 32 {
		f.tooMany = true
		return errors.New("too many files")
	}
	if value == "" {
		return errors.New("invalid selection")
	}
	f.paths = append(f.paths, value)
	return nil
}

// selectedInput opens only an explicitly selected file and closes it after its bounded read.
type selectedInput struct {
	path           string
	file           *os.File
	opened, failed bool
}

// close releases an opened input and allows the command's deferred cleanup to run repeatedly.
func (s *selectedInput) close() {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
}

// Read lazily opens a selected regular file without blocking on a FIFO and closes it on completion.
func (s *selectedInput) Read(b []byte) (int, error) {
	if !s.opened {
		s.opened = true
		// Nonblocking open prevents a regular-file-to-FIFO race; content never selects paths.
		// #nosec G304 -- the command caller explicitly selects this local path.
		file, err := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			s.failed = true
			return 0, errors.New("unreadable selection")
		}
		s.file = file
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			s.failed = true
			s.close()
			return 0, errors.New("invalid selection")
		}
	}
	if s.file == nil {
		return 0, io.EOF
	}
	n, err := s.file.Read(b)
	if err != nil {
		if !errors.Is(err, io.EOF) {
			s.failed = true
		}
		s.close()
	}
	return n, err
}
