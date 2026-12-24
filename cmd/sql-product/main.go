// The sql-product command publishes one PostgreSQL table as a read-only HTTPS data product.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/devantler-tech/khoist/internal/httpserver"
	"github.com/devantler-tech/khoist/internal/sqlproduct"
)

// main reports only configuration and listener failures; query failures stay inside the handler.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		slog.Error("run SQL product", "error", err)
		os.Exit(1)
	}
}

// run serves the fixed query until interrupted.
func run(ctx context.Context, arguments []string) error {
	flags := flag.NewFlagSet("sql-product", flag.ContinueOnError)
	address := flags.String("listen-address", ":8443", "Address for the read-only HTTPS API.")
	host := flags.String("database-host", "", "Full DNS name of the PostgreSQL server.")
	database := flags.String("database-name", "app", "Database that holds public.catalog_rows.")
	credentials := flags.String("credentials", "/etc/sql-product/credentials",
		"Directory with the reader's username and password files.")
	authority := flags.String("database-ca", "/etc/sql-product/database-ca/ca.crt",
		"CA certificate that signed the database's certificate.")
	certificate := flags.String(
		"tls-cert",
		"/etc/sql-product/tls/tls.crt",
		"Certificate for the API.",
	)
	key := flags.String("tls-key", "/etc/sql-product/tls/tls.key", "Private key for the API.")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unsupported SQL product arguments")
	}
	source, err := sqlproduct.NewSource(*host, *database, *credentials, *authority)
	if err != nil {
		return err
	}
	return httpserver.RunTLS(ctx, *address, *certificate, *key, sqlproduct.NewHandler(source.Read))
}
