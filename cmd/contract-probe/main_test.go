package main

import (
	"strings"
	"testing"
)

func TestRunRejectsUnexpectedArgumentsBeforeConfig(t *testing.T) {
	t.Setenv("CONTRACT_READINESS_ENABLED", "not-a-boolean")

	err := run([]string{"--unexpected"})
	if err == nil {
		t.Fatal("expected error for unexpected argument, got nil")
	}
	if !strings.Contains(err.Error(), "takes no arguments") {
		t.Fatalf("expected argument error before config check, got %q", err.Error())
	}
}

func TestRunWithoutArgumentsChecksConfig(t *testing.T) {
	t.Setenv("CONTRACT_READINESS_ENABLED", "not-a-boolean")

	err := run(nil)
	if err == nil {
		t.Fatal("expected config error for invalid CONTRACT_READINESS_ENABLED, got nil")
	}
	if !strings.Contains(err.Error(), "CONTRACT_READINESS_ENABLED") {
		t.Fatalf("expected CONTRACT_READINESS_ENABLED error, got %q", err.Error())
	}
}
