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

// ValidProbeTarget is the URL check shared by the probe and its Deployment observer.
func ValidProbeTarget(value string) bool {
	target, err := url.Parse(value)
	return err == nil && target.Scheme == "https" && target.Hostname() != "" &&
		target.User == nil && !strings.Contains(value, "$(") &&
		!strings.ContainsAny(value, "#\\") &&
		target.RawQuery == "" && !target.ForceQuery &&
		target.Fragment == "" && target.Opaque == ""
}

// ValidPort accepts an absent port or one from 1 to 65535, and rejects a colon without a port.
func ValidPort(parsed *url.URL) bool {
	port := parsed.Port()
	if port == "" {
		return !strings.HasSuffix(parsed.Host, ":")
	}
	number, err := strconv.Atoi(port)
	return err == nil && number >= 1 && number <= 65535
}
