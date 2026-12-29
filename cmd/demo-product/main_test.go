package main

import (
	"flag"
	"io"
	"os"
	"strings"
	"testing"
)

// TestRejectsExtraArgumentsBeforeStartingServer rejects words Go would otherwise ignore,
// such as a bare port, and points at the documented flag instead.
func TestRejectsExtraArgumentsBeforeStartingServer(t *testing.T) {
	for _, args := range [][]string{{":9090"}, {"--listen-address", "127.0.0.1:18080", "extra"}, {"--", ":9090"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			priorFlags, priorArgs := flag.CommandLine, os.Args
			t.Cleanup(func() { flag.CommandLine = priorFlags; os.Args = priorArgs })
			flag.CommandLine = flag.NewFlagSet("demo-product", flag.ContinueOnError)
			flag.CommandLine.SetOutput(io.Discard)
			os.Args = append([]string{"demo-product"}, args...)
			err := run()
			if err == nil || !strings.Contains(err.Error(), "unsupported demo product arguments") ||
				!strings.Contains(err.Error(), "--listen-address") {
				t.Fatalf("extra arguments were not refused with a --listen-address hint: %v", err)
			}
		})
	}
}
