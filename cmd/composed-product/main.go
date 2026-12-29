// The composed-product command publishes one HTTPS data product built from two others.
package main

import (
	"context"
	"errors"
	"flag"

	"github.com/devantler-tech/khoist/internal/composedproduct"
	"github.com/devantler-tech/khoist/internal/httpserver"
)

// main reports only configuration and listener failures; producer failures stay inside the handler.
func main() { httpserver.RunCommand("composed product", run) }

// run serves the composition until interrupted.
func run(ctx context.Context, arguments []string) error {
	flags := flag.NewFlagSet("composed-product", flag.ContinueOnError)
	address := flags.String("listen-address", ":8443", "Address for the read-only HTTPS API.")
	rows := flags.String("rows-url", "", "HTTPS address of the rows product's published output.")
	export := flags.String(
		"export-url",
		"",
		"HTTPS address of the export product's published output.",
	)
	authority := flags.String(
		"producer-ca",
		"",
		"Optional CA certificate that signed the producers' certificates; the system's roots otherwise.",
	)
	certificate := flags.String(
		"tls-cert",
		"/etc/composed-product/tls/tls.crt",
		"Certificate for the API.",
	)
	key := flags.String("tls-key", "/etc/composed-product/tls/tls.key", "Private key for the API.")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		// The word may be a producer's address, which this program never logs.
		return errors.New("unexpected argument; use --listen-address to choose the address")
	}
	producers, err := composedproduct.NewProducers(*rows, *export, *authority)
	if err != nil {
		return err
	}
	return httpserver.RunTLS(
		ctx,
		*address,
		*certificate,
		*key,
		composedproduct.NewHandler(producers.Read),
	)
}
