package publicurl

import (
	"net/url"
	"strings"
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

func TestValidURN(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]bool{
		"urn:example:products:sales":            true,
		"urn:ab:x":                              true,
		"urn:a-b:x":                             true,
		"urn:Ex-1:item_1.2-3:v1":                true,
		"urn:" + strings.Repeat("a", 32) + ":x": true,
		"urn:" + strings.Repeat("a", 33) + ":x": false,
		"urn:a:x":                               false,
		"urn:ex:":                               false,
		"URN:ex:x":                              false,
		"urn:ex:a/b":                            false,
		"urn:ab-:x":                             false,
		"urn:-ab:x":                             false,
		"urn:ex:a b":                            false,
		"urn:e x:x":                             false,
		"urn:ex:x\n":                            false,
		"":                                      false,
	} {
		if got := ValidURN(value); got != want {
			t.Errorf("ValidURN(%q) = %t, want %t", value, got, want)
		}
	}
}
