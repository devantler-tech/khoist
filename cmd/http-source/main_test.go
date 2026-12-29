package main

import (
	"flag"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestRejectsTrailingArgumentsBeforeConfiguration rejects options that Go would otherwise ignore.
func TestRejectsTrailingArgumentsBeforeConfiguration(t *testing.T) {
	for _, test := range []struct {
		arguments []string
		word      string
	}{
		{[]string{":9090"}, ":9090"},
		{[]string{"export", "--listen-address", "127.0.0.1:18080"}, "export"},
		{[]string{"--", "--source-config", "/unreadable/config"}, "--source-config"},
	} {
		t.Run(strings.Join(test.arguments, " "), func(t *testing.T) {
			priorFlags, priorArgs := flag.CommandLine, os.Args
			t.Cleanup(func() { flag.CommandLine = priorFlags; os.Args = priorArgs })
			flag.CommandLine = flag.NewFlagSet("http-source", flag.ContinueOnError)
			flag.CommandLine.SetOutput(io.Discard)
			os.Args = append([]string{"http-source"}, test.arguments...)
			t.Setenv("HTTP_SOURCE_ENABLED", "invalid")
			want := "unexpected argument " + strconv.Quote(test.word)
			if err := run(); err == nil || !strings.Contains(err.Error(), want) ||
				!strings.Contains(err.Error(), "--listen-address") {
				t.Fatalf("ignored trailing arguments before reading configuration: %v", err)
			}
		})
	}
}

// TestNamedArgumentsReachTheSelectedListener preserves supported operator options.
func TestNamedArgumentsReachTheSelectedListener(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	priorFlags, priorArgs := flag.CommandLine, os.Args
	t.Cleanup(func() { flag.CommandLine = priorFlags; os.Args = priorArgs })
	flag.CommandLine = flag.NewFlagSet("http-source", flag.ContinueOnError)
	flag.CommandLine.SetOutput(io.Discard)
	os.Args = []string{
		"http-source",
		"--listen-address",
		listener.Addr().String(),
		"--source-config",
		"/unreadable/config",
	}
	t.Setenv("HTTP_SOURCE_ENABLED", "false")
	if err := run(); err == nil || !strings.Contains(err.Error(), "listen for queries") {
		t.Fatalf("named arguments failed before the selected listener: %v", err)
	}
}
