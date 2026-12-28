package config

import (
	"strings"
	"testing"
	"time"
)

// TestConnectorReadinessEnabled verifies default-off configuration and rejects malformed release settings.
func TestConnectorReadinessEnabled(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		value         string
		want, invalid bool
	}{{value: ""}, {value: "false"}, {value: "true", want: true}, {value: "sometimes", invalid: true}} {
		t.Run(test.value, func(t *testing.T) {
			t.Parallel()
			got, err := ConnectorReadinessEnabled(test.value)
			if got != test.want || (err != nil) != test.invalid {
				t.Fatalf("value %q: enabled=%t, error=%v", test.value, got, err)
			}
			if err != nil && !strings.Contains(err.Error(), "CONNECTOR_READINESS_ENABLED") {
				t.Fatalf("invalid setting not named: %v", err)
			}
		})
	}
}

// TestProvisionedSourcesEnabled verifies default-off parsing and actionable errors for invalid settings.
func TestProvisionedSourcesEnabled(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		value           string
		want, wantError bool
	}{
		{value: ""}, {value: "false"}, {value: "true", want: true}, {value: "sometimes", wantError: true},
	} {
		t.Run(test.value, func(t *testing.T) {
			t.Parallel()
			got, err := ProvisionedSourcesEnabled(test.value)
			if got != test.want || (err != nil) != test.wantError {
				t.Fatalf("enabled = %t, error = %v", got, err)
			}
			if err != nil && !strings.Contains(err.Error(), "PROVISIONED_SOURCES_ENABLED") {
				t.Fatalf("error must name the invalid setting: %v", err)
			}
		})
	}
}

// TestObservationInterval keeps the unset default to the controller and rejects unusable intervals.
func TestObservationInterval(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		value   string
		want    time.Duration
		invalid bool
	}{
		{value: ""},
		{value: "5s", want: 5 * time.Second},
		{value: "1s", want: time.Second},
		{value: "30s", want: 30 * time.Second},
		{value: "999ms", invalid: true},
		{value: "31s", invalid: true},
		{value: "1h", invalid: true},
		{value: "0s", invalid: true},
		{value: "-5s", invalid: true},
		{value: "often", invalid: true},
	} {
		t.Run(test.value, func(t *testing.T) {
			t.Parallel()
			got, err := ObservationInterval(test.value)
			if got != test.want || (err != nil) != test.invalid {
				t.Fatalf("value %q: interval=%s, error=%v", test.value, got, err)
			}
			if err != nil && !strings.Contains(err.Error(), "OBSERVATION_INTERVAL") {
				t.Fatalf("invalid setting not named: %v", err)
			}
		})
	}
}
