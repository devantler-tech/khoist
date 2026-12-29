package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestMainReturnsAfterHelp(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"composed-product", "-h"}
	main()
}

// TestRejectsTrailingArgumentsBeforeConfiguration names the first unexpected word.
func TestRejectsTrailingArgumentsBeforeConfiguration(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		arguments []string
		word      string
	}{
		{[]string{":9090"}, ":9090"},
		{[]string{"extra", "second"}, "extra"},
		{[]string{"--", "--rows-url"}, "--rows-url"},
	} {
		t.Run(strings.Join(test.arguments, " "), func(t *testing.T) {
			t.Parallel()

			want := "unexpected argument " + strconv.Quote(test.word)
			if err := run(t.Context(), test.arguments); err == nil ||
				!strings.Contains(err.Error(), want) ||
				!strings.Contains(err.Error(), "--listen-address") {
				t.Fatalf("unexpected argument was not reported before configuration: %v", err)
			}
		})
	}
}

// TestRefusesToStartWithoutItsConfiguration reports a broken deployment at start instead of on first use.
func TestRefusesToStartWithoutItsConfiguration(t *testing.T) {
	producers := []string{
		"--listen-address",
		"127.0.0.1:0",
		"--rows-url",
		"https://rows.example/api/rows",
		"--export-url",
		"https://export.example/api/data",
	}
	for name, test := range map[string]struct {
		arguments []string
		want      string
	}{
		"no producers":   {nil, "both producers need an HTTPS address"},
		"extra argument": {append(append([]string{}, producers...), "extra"), `unexpected argument "extra"`},
		"no certificate": {append(append([]string{}, producers...), "--tls-cert", "/missing"), "certificate is unavailable"},
	} {
		if err := run(
			t.Context(),
			test.arguments,
		); err == nil ||
			!strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
