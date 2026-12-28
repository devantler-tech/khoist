// Package publicurl holds the public identifier rules that several projections share.
package publicurl

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var urnPattern = regexp.MustCompile(
	`^urn:[A-Za-z0-9][A-Za-z0-9-]{0,30}[A-Za-z0-9]:[A-Za-z0-9:._-]+$`,
)

// ValidURN accepts the restricted URN profile that catalog identities use.
func ValidURN(value string) bool { return urnPattern.MatchString(value) }

// ValidPort accepts an absent port or one from 1 to 65535, and rejects a colon without a port.
func ValidPort(parsed *url.URL) bool {
	port := parsed.Port()
	if port == "" {
		return !strings.HasSuffix(parsed.Host, ":")
	}
	number, err := strconv.Atoi(port)
	return err == nil && number >= 1 && number <= 65535
}
