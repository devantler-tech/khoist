package replay

import (
	"strings"
	"testing"
)

func TestSeed(t *testing.T) {
	for value, want := range map[string]uint64{"": usual, "7": 7} {
		t.Setenv(Setting, value)
		if got, err := Seed(); got != want || err != nil {
			t.Errorf("%q gives %d, %v", value, got, err)
		}
	}
	t.Setenv(Setting, "today")
	if _, err := Seed(); err == nil || !strings.Contains(err.Error(), Setting) {
		t.Errorf("a wrong seed gives %v", err)
	}
}
