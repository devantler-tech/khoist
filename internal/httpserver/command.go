package httpserver

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

// RunCommand calls run with the command's arguments until an interrupt or termination signal, and
// ends the process with status 1 after logging "run <name>" when run fails.
func RunCommand(name string, run func(ctx context.Context, arguments []string) error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		slog.Error("run "+name, "error", err)
		os.Exit(1)
	}
}
