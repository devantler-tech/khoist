package main

import (
	"os"
	"strings"
	"testing"
)

func TestMainReturnsAfterHelp(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"composed-product", "-h"}
	main()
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
		"extra argument": {append(append([]string{}, producers...), "extra"), `unexpected argument "extra"; use --listen-address`},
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
