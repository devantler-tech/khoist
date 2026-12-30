// The dsp-catalog command exports public provider-bound catalog metadata offline.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"

	"github.com/devantler-tech/khoist/internal/dataspace"
	"github.com/devantler-tech/khoist/pkg/featureflag"
)

var optionName = regexp.MustCompile(`^-[A-Za-z][A-Za-z0-9-]{0,62}$`)

// main reports errors separately from catalog output and returns a failing exit status.
func main() {
	if err := run(os.Args[1:], os.Getenv("DSP_CATALOG_EXPORT_ENABLED"), os.Stdout); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run parses flags, evaluates the OpenFeature gate before opening inputs, and writes only a complete export.
func run(args []string, setting string, out io.Writer) error {
	const usage = "usage: dsp-catalog --catalog FILE --bindings FILE"
	flags := flag.NewFlagSet("dsp-catalog", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	catalog := flags.String("catalog", "", "Local DCAT snapshot JSON file")
	bindings := flags.String("bindings", "", "Local provider binding JSON file")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(out)
			flags.Usage()
			return nil
		}
		message := err.Error()
		switch message {
		case "flag needs an argument: -catalog":
			return errors.New("--catalog requires a file\n" + usage)
		case "flag needs an argument: -bindings":
			return errors.New("--bindings requires a file\n" + usage)
		}
		// Other parse errors can contain input values. Include only a plain option name.
		name, unknown := strings.CutPrefix(message, "flag provided but not defined: ")
		if unknown && optionName.MatchString(name) {
			return fmt.Errorf("%w\n%s", err, usage)
		}
		return errors.New(usage)
	}
	if setting != "" && setting != "false" && setting != "true" {
		return errors.New("DSP_CATALOG_EXPORT_ENABLED must be true or false")
	}
	client, err := featureflag.NewClient(
		"dsp-catalog",
		featureflag.NewProvider(map[string]bool{"dsp-catalog-export": setting == "true"}),
	)
	if err != nil {
		return fmt.Errorf("configure DSP export flag: %w", err)
	}
	if !featureflag.Enabled(context.Background(), client, "dsp-catalog-export") {
		return errors.New(
			"DSP catalog export is disabled; set DSP_CATALOG_EXPORT_ENABLED=true to opt in",
		)
	}
	var missing []string
	if *catalog == "" {
		missing = append(missing, "--catalog")
	}
	if *bindings == "" {
		missing = append(missing, "--bindings")
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s required\n%s", strings.Join(missing, " and "), usage)
	}
	if flags.NArg() != 0 {
		return errors.New(usage)
	}
	source, err := openInput(*catalog)
	if err != nil {
		return fmt.Errorf("--catalog: %w", err)
	}
	defer func() { _ = source.Close() }()
	provider, err := openInput(*bindings)
	if err != nil {
		return fmt.Errorf("--bindings: %w", err)
	}
	defer func() { _ = provider.Close() }()
	b, err := dataspace.Export(source, provider)
	if err != nil {
		return err
	}
	if _, err := out.Write(b); err != nil {
		return errors.New("unable to write catalog")
	}
	return nil
}

// Inputs are operator-selected public regular files, never URLs or stdin streams.
func openInput(path string) (*os.File, error) {
	return openInputWith(path, os.OpenFile)
}

// openInputWith validates the opened descriptor, including a replaced selection.
func openInputWith(
	path string,
	open func(string, int, os.FileMode) (*os.File, error),
) (*os.File, error) {
	// #nosec G304 -- an operator explicitly selects both local input paths; no
	// network request or catalog content influences filesystem access.
	// Nonblocking open lets descriptor validation reject a replaced FIFO without a writer.
	f, err := open(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("open input: unable to read file")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("open input: provide a readable regular file")
	}
	return f, nil
}
