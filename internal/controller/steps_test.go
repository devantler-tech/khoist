package controller

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The keys are production call sites, in execution order within each
// function. Include every local stage and every read or publication. A new
// helper, read, write, gate, condition or reason needs a fault case here.
func TestControllerFaultInventory(t *testing.T) {
	t.Parallel()
	steps := []struct {
		stage, calls, states string
		exercise             func(*testing.T)
	}{
		{
			"Reconcile",
			"waitForAPI finishAPIWork reconcile apiRetry",
			"",
			TestProductReadAndWriteErrorsStayPrivate,
		},
		{
			"apiRetry",
			"apiUnavailable readProduct apiUnavailable resumeAPI",
			"",
			TestSharedAPIBackoff,
		},
		{"SetupWithManager", "APIBackoffEnabled IndexField retryLimiter", "", func(t *testing.T) {
			t.Helper()
			t.Run("backoff", TestAPIBackoffGate)
			t.Run("index", TestProducerIndexRegistrationFailure)
			t.Run("retry", TestRetryBurstIsBounded)
		}},
		{"indexProductInputs", "resolvedReference", "", TestDependencyIndexSelection},
		{
			"DeclaredInputCompatibility",
			"inputCompatibility",
			"",
			TestCompositionReportsMalformedEdges,
		},
		{"EnableReadinessDiagnostics", "handler", "", TestReadinessDiagnosticsGate},
		{"handler", "change change", "", TestReadinessMetricsFollowWatch},
		{"change", "readinessIndex readinessIndex", "", TestReadinessMetricsFollowWatch},
		{
			"reconcile",
			"readProduct observeConnector observeContracts observeSource observeComposition readProduct producerReady hasOutput",
			"ProductDeleting DependenciesReady CrossNamespaceDependencyDenied DependencyNotFound DependencyUnavailable DependencyNotReady OutputNotFound",
			TestDeletingProductWithdrawsStatus,
		},
		{
			"requestsForDependency",
			"CompositionEnabled List",
			"",
			TestMissedProducerWatch,
		},
		{
			"observeSource",
			"SourcesEnabled EngineProvidersEnabled RESTMapper Observe",
			"SourceFeatureDisabled EngineProviderFeatureDisabled",
			TestSourceCauseSurvivesCompositionReadError,
		},
		{
			"observeConnector",
			"ConnectorsEnabled Observe",
			"ConnectorFeatureDisabled",
			TestConnectorRecoveryAndRemoval,
		},
		{
			"observeContracts",
			"ContractsEnabled checkContracts",
			"ContractFeatureDisabled",
			TestContractURLBindingAndRecovery,
		},
		{
			"checkContracts",
			"ObserveContract",
			"ContractChecksInvalid ContractOutputNotFound ContractsReady",
			TestSharedProbeRollout,
		},
		{
			"observeComposition",
			"CompositionEnabled visit resolvedReference findOutput inputCompatibility publicLineage producerReady",
			"CompositionFeatureDisabled CompositionVerified DependencyUnobserved DependencyMetadataInvalid InputReady",
			TestLineageDoesNotCopyPrivateURLs,
		},
		{
			"visit",
			"resolvedReference readProduct visit inputCompatibility producerReady",
			"DependencyCycle CompositionLimitExceeded",
			TestCompositionRejectsCycles,
		},
		{
			"inputCompatibility",
			"findOutput",
			"ContractIncompatible",
			TestCompositionContractCompatibility,
		},
		{"readProduct", "Get", "", TestProducerSnapshotBoundaries},
		{
			"updateStatusIfChanged",
			"Update resumeAPI reportTransitions",
			"",
			TestNoSpeculativeEvents,
		},
		{"reportTransitions", "Eventf", "", TestSimultaneousUpdates},
	}
	calls, reasons := controllerInventory(t)
	for _, step := range steps {
		if got, ok := calls[step.stage]; !ok || strings.Join(got, " ") != step.calls {
			t.Errorf(
				"%s: check missing fault coverage, saw %v, expected %s",
				step.stage,
				got,
				step.calls,
			)
		}
		delete(calls, step.stage)
		for _, state := range strings.Fields(step.states) {
			if !reasons[state] {
				t.Errorf("unknown reason %s", state)
			}
			delete(reasons, state)
		}
		t.Run(step.stage, step.exercise)
	}
	if len(calls) != 0 || len(reasons) != 0 {
		t.Errorf("missing fault cases for steps %v or states %v", calls, reasons)
	}
}

func controllerInventory(t *testing.T) (map[string][]string, map[string]bool) {
	t.Helper()
	calls := map[string][]string{}
	reasons := map[string]bool{}
	stages := map[string]bool{}
	var funcs []*ast.FuncDecl
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range paths {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if f, ok := decl.(*ast.FuncDecl); ok {
				stages[f.Name.Name] = true
				funcs = append(funcs, f)
			}
		}
	}
	state := regexp.MustCompile(`^"[A-Z][a-z]+[A-Z][A-Za-z]+"$`)
	// Exclude the repeated setters at early returns. The single write inside
	// updateStatusIfChanged is counted separately and tested under contention.
	localSkip := strings.Fields(
		"updateStatusIfChanged Error observationInterval setReadiness setCompositionCondition compositionLimit apiFailureMessage publicLineageURL compatibleVersion",
	)
	external := strings.Fields(
		"Get List Watch Patch Update Delete Create DeleteAllOf Apply Observe ObserveContract Eventf RESTMapper IndexField",
	)
	for _, f := range funcs {
		parent := f.Name.Name
		ast.Inspect(f.Body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.BasicLit:
				if state.MatchString(node.Value) && node.Value != `"ObserveReadiness"` {
					reasons[strings.Trim(node.Value, "\"")] = true
				}
			case *ast.CallExpr:
				name := ""
				switch fn := node.Fun.(type) {
				case *ast.Ident:
					if stages[fn.Name] && !slices.Contains(localSkip, fn.Name) {
						name = fn.Name
					}
				case *ast.SelectorExpr:
					method := fn.Sel.Name
					if slices.Contains(external, method) || strings.HasSuffix(method, "Enabled") ||
						(stages[method] && !slices.Contains(localSkip, method)) {
						name = method
					}
				}
				if name != "" {
					calls[parent] = append(calls[parent], name)
				}
			}
			return true
		})
	}
	return calls, reasons
}

func TestConditionInventory(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(
		token.NewFileSet(),
		"../../api/v1alpha1/dataproduct_types.go",
		nil,
		parser.SkipObjectResolution,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]func(*testing.T){
		"Ready":            TestDeletionDuringStatusWrite,
		"CompositionReady": TestCompositionLineageRecovery,
		"SourceReady":      TestProviderReconciliation,
		"ConnectorReady":   TestConnectorObservationContinuesDuringOtherFailures,
		"ContractsReady":   TestContractChecksRemainIndependentAndDetach,
	}
	ast.Inspect(file, func(n ast.Node) bool {
		v, ok := n.(*ast.ValueSpec)
		if !ok || len(v.Names) == 0 || !strings.HasPrefix(v.Names[0].Name, "Condition") {
			return true
		}
		for _, value := range v.Values {
			key, err := strconv.Unquote(astString(value))
			if err != nil || want[key] == nil {
				t.Fatalf("no lifecycle case for %s", v.Names[0].Name)
			}
			t.Run(key, want[key])
			delete(want, key)
		}
		return true
	})
	if len(want) != 0 {
		t.Fatal("condition removed without updating lifecycle tests")
	}
}

func astString(e ast.Expr) string {
	if s, ok := e.(*ast.BasicLit); ok {
		return s.Value
	}
	return ""
}
