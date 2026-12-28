package publicurl

import (
	"net/url"
	"testing"
)

func TestValidPort(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]bool{
		"https://example.test/":         true,
		"https://example.test:1/":       true,
		"https://example.test:65535/":   true,
		"https://[2001:db8::1]/":        true,
		"https://[2001:db8::1]:443/":    true,
		"https://example.test:/":        false,
		"https://[2001:db8::1]:/":       false,
		"https://example.test:0/":       false,
		"https://example.test:65536/":   false,
		"https://example.test:9999999/": false,
	} {
		parsed, err := url.Parse(value)
		if err != nil {
			t.Fatal(err)
		}
		if got := ValidPort(parsed); got != want {
			t.Errorf("ValidPort(%q) = %t, want %t", value, got, want)
		}
	}
}
