// The composed-product command publishes one HTTPS data product built from two others.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/devantler-tech/khoist/internal/composedproduct"
	"github.com/devantler-tech/khoist/internal/httpserver"
)

// main reports only configuration and listener failures; producer failures stay inside the handler.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		slog.Error("run composed product", "error", err)
		os.Exit(1)
	}
}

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
		return errors.New("unsupported composed product arguments")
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
