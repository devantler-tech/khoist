package composedproduct

import (
	"net/http"
	"strings"
	"testing"
)

func TestAmbiguousRowsNeverReplaceData(t *testing.T) {
	for name, body := range map[string]string{
		"collection": "{\"rows\":[{\"id\":\"a\",\"value\":\"first\"}],\"rows\":[]}",
		"identifier": "{\"rows\":[{\"id\":\"a\",\"\\u0069d\":\"b\",\"value\":\"first\"}]}",
		"value":      "{\"rows\":[{\"id\":\"a\",\"value\":\"first\",\"value\":\"last\"}]}",
	} {
		t.Run(name, func(t *testing.T) {
			code, data, logged := compose(t, answer(body), answer(goodExport))
			if code != http.StatusServiceUnavailable || data != "a producer is unavailable\n" ||
				!strings.Contains(logged, "input=rows") ||
				strings.Contains(logged, "first") {
				t.Errorf(
					"ambiguous %s was not rejected as a rows contract failure (%d)",
					name,
					code,
				)
			}
			requireComposed(t, goodRows)
		})
	}
}
