package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// boundedBash prepares one script that cannot outlive two seconds; its context reports a timeout.
func boundedBash(
	t *testing.T,
	script string,
	arguments ...string,
) (context.Context, *exec.Cmd) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	t.Cleanup(cancel)
	return ctx, exec.CommandContext(ctx, "bash", append([]string{"-c", script}, arguments...)...)
}

// budgetCommand prepares commands that run after sourcing the shared deadline helpers.
func budgetCommand(
	t *testing.T,
	directory, commands string,
) (context.Context, *exec.Cmd) {
	t.Helper()
	helper, err := filepath.Abs("../budget.sh")
	if err != nil {
		t.Fatal(err)
	}
	return boundedBash(
		t,
		`set -euo pipefail; work_deadline=$((SECONDS+60)); test_dir=$1; started_at=$SECONDS; source "$2"; `+commands,
		"budget-test",
		directory,
		helper,
	)
}

// TestAuditReadRejectsExpiredPhase prevents observation from consuming the cleanup reserve.
func TestAuditReadRejectsExpiredPhase(t *testing.T) {
	for _, scriptPath := range []string{"../runtime.sh"} {
		t.Run(scriptPath, func(t *testing.T) {
			testAuditReadRejectsExpiredPhase(t, scriptPath)
		})
	}
}

// testAuditReadRejectsExpiredPhase exercises the repository's actual audit-reader function.
func testAuditReadRejectsExpiredPhase(t *testing.T, scriptPath string) {
	script, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	_, function, found := strings.Cut(string(script), "\naudit_reads() {\n")
	if !found {
		t.Fatal("audit reader function missing")
	}
	body, _, found := strings.Cut(function, "\n}\n")
	if !found {
		t.Fatal("audit reader function is incomplete")
	}
	dir := t.TempDir()
	stub := "#!/usr/bin/env bash\nprintf '%s\\n' audit-docker-called >&2\nprintf '%s\\n' '{\"stage\":\"ResponseComplete\",\"verb\":\"get\"}'\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, command := budgetCommand(
		t,
		dir,
		`work_deadline=60; control_node=owned-node; audit_reads() {`+"\n"+body+"\n"+`}; phase_deadline=0; audit_reads`,
	)
	command.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	output, err := command.CombinedOutput()
	if ctx.Err() != nil || err == nil || strings.Contains(string(output), "audit-docker-called") {
		t.Fatalf("expired phase must reject before reading the node: %v: %s", err, output)
	}
}

// TestProviderPhaseBudget checks deadline clamping and rejects incomplete observations.
func TestProviderPhaseBudget(t *testing.T) {
	for _, tt := range []struct {
		name, commands string
		wantSuccess    bool
	}{
		{"valid phase", `phase acceptance 30; remaining`, true},
		{"zero budget", `phase acceptance 0`, false},
		{"negative budget", `phase acceptance -1`, false},
		{"invalid budget", `phase acceptance invalid`, false},
		{"expired outer budget", `work_deadline=0; phase acceptance 30`, false},
		{"clamped to outer deadline", `work_deadline=$((SECONDS+5)); phase acceptance 60; test "$phase_deadline" -eq "$work_deadline"`, true},
		{"partial failed observation", `phase_deadline=0; plausible() { echo '{"ready":true}'; return 7; }; wait_for acceptance plausible`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, command := budgetCommand(t, t.TempDir(), tt.commands)
			output, err := command.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatal("budget helper did not terminate")
			}
			if (err == nil) != tt.wantSuccess {
				t.Fatalf("success = %v, want %v: %s", err == nil, tt.wantSuccess, output)
			}
			if !tt.wantSuccess && strings.Contains(string(output), "PASS:") {
				t.Fatal("incomplete evidence was reported as passing")
			}
		})
	}
}

// TestProviderBudgetRejectsShellFunctions prevents assertions from bypassing process deadlines.
func TestProviderBudgetRejectsShellFunctions(t *testing.T) {
	ctx, command := budgetCommand(
		t,
		t.TempDir(),
		`phase acceptance 30; kube() { echo must-not-run; }; bounded kube exec writer`,
	)
	output, err := command.CombinedOutput()
	if ctx.Err() != nil || err == nil ||
		!strings.Contains(string(output), "bounded requires an external executable") {
		t.Fatalf("expected explicit rejection before timeout executes: %v: %s", err, output)
	}
	if strings.Contains(string(output), "must-not-run") {
		t.Fatal("shell function executed outside the timeout boundary")
	}
}
