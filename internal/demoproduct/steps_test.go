package demoproduct_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Keep the products independent. Inspect their source without importing the
// database driver into another product. A new stage, route or additional I/O
// operation must name a real regression test in the package that owns it.
func TestDataPlaneStepsHaveFaultCases(t *testing.T) {
	type coverage struct{ test, steps string }
	for dir, rows := range map[string][]coverage{
		"../sqlproduct": {
			{"TestOnlyTheFixedReadsAreServed", "NewHandler rowsPath /healthz /openapi.json contract"},
			{"TestSourceRejectsUnsafeTargets", "NewSource"},
			{"TestConnectionNeedsEveryProjectedFile", "config credential config.credential config.credential"},
			{"TestUnreadableProjectionRecovery", "readProjection readProjection.OpenFile readProjection.ReadAll"},
			{"TestConcurrentReadsAreBounded", "NewHandler.read"},
			{"TestLocalPostgresRecovery", "Read Read.ConnectConfig Read.Query Read.CollectRows"},
			{"TestDatabaseFaultsAndRecovery", "reason databaseReason unavailable"},
			{"TestFailuresHideTheirCause", "validate writeJSON writeJSON.Encode"},
		},
		"../composedproduct": {
			{"TestRejectsWritesAndParameters", "NewHandler /healthz /openapi.json summaryPath contract"},
			{"TestRequiresVerifiedHTTPS", "NewProducers publishedAddress client client.OpenFile client.ReadAll"},
			{"TestFailureCancelsTheOtherProducer", "NewHandler.read Read Read.fetch Read.fetch"},
			{"TestProducerResponseRecovery", "fetch fetch.Do fetch.ReadAll named Error Unwrap reason unavailable"},
			{"TestAmbiguousRowsNeverReplaceData", "decodeRows"},
			{"TestNeverPublishesPartialData", "encode encode.Encode writeJSON writeJSON.Write"},
		},
		"../contractprobe": {
			{"TestProbeOpenFeatureAndRequestBoundary", "NewService ServeHTTP /healthz /readyz"},
			{"TestProbeBoundsConcurrencyAndCancellation", "readiness readiness.fetch"},
			{"TestRangeDoesNotProveReachability", "fetch fetch.Do fetch.Copy readiness.WriteString"},
			{"TestCompletedFailureDiagnostics", "failureReason unavailableObservation"},
			{"TestMetricsScrapeKeepsCompletedObservation", "/metrics Gather Close"},
		},
		"../httpsource": {
			{"TestFixedReadOnlyBoundary", "NewService PublicHandler ManagementHandler responseBoundary readRequest /healthz /api/data"},
			{"TestReleaseGate", "/openapi.json PublicHandler.WriteString isEnabled query.record"},
			{"TestSecretRotationAndRecovery", "readConfig readConfig.OpenFile readConfig.ReadAll"},
			{"TestQuerySaturationLeavesReadinessCapacity", "query query.fetch readiness readiness.fetch"},
			{"TestStreamingLimitsAndCancellation", "fetch fetch.Do fetch.ReadAll Close"},
			{"TestExportFaultsAndRecovery", "/readyz query.record query.Write readiness.record readiness.WriteString readiness.WriteString readiness.WriteString"},
			{"TestMetricsSerializationRetainsOneCompletedSample", "/metrics record Gather"},
		},
		"../demoproduct": {
			{"TestPublicURLValidation", "NewHandlerWithOptions"},
			{"TestHandlerRejectsUnsupportedMethods", "NewHandler /healthz /api/observations /openapi.json observationsHandler observationsHandler.Query observationsHandler.Encode openAPIHandler openAPIHandler.Write"},
			{"TestRetiredPresentationRoutes", "registerReleaseSurface registerReleaseSurface.ServeHTML registerReleaseSurface.ServeAsset registerReleaseSurface.Write GET:/ksail-releases/ui GET:/ksail-releases/assets/{asset} GET:/ksail-releases/openapi.json"},
		},
		"../../cmd/sql-product": {
			{"TestMainReturnsAfterHelp", "main"},
			{"TestRefusesToStartWithoutItsConfiguration", "run"},
			{"TestServesHTTPSAndReloadsItsCertificate", "run.RunTLS"},
		},
	} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			steps, tests := publishedSteps(t, dir)
			var covered []string
			for _, row := range rows {
				if !tests[row.test] || row.steps == "" {
					t.Errorf("%s: missing fault test or step for %q", dir, row.test)
				}
				covered = append(covered, strings.Fields(row.steps)...)
			}
			slices.Sort(steps)
			slices.Sort(covered)
			if !slices.Equal(steps, covered) {
				t.Errorf(
					"%s: update the fault cases\nobserved %v\ncovered  %v",
					dir,
					steps,
					covered,
				)
			}
		})
	}
}

func publishedSteps(t *testing.T, dir string) ([]string, map[string]bool) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("read %s: %v", dir, err)
	}
	tests := map[string]bool{}
	var steps []string
	for _, path := range files {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			name := fn.Name.Name
			if strings.HasSuffix(path, "_test.go") {
				if strings.HasPrefix(name, "Test") && fn.Recv == nil && fn.Body != nil &&
					len(fn.Body.List) > 0 {
					tests[name] = true
				}
				continue
			}
			steps = append(steps, name)
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				switch expr := node.(type) {
				case *ast.CallExpr:
					var operation string
					switch callee := expr.Fun.(type) {
					case *ast.SelectorExpr:
						operation = callee.Sel.Name
					case *ast.Ident:
						operation = callee.Name
					}
					switch operation {
					case "Handle", "HandleFunc":
						steps = append(steps, routeName(expr.Args[0]))
					case "OpenFile",
						"ReadFile",
						"ReadAll",
						"Copy",
						"Write",
						"WriteString",
						"Encode",
						"ConnectConfig",
						"Query",
						"CollectRows",
						"Do",
						"RunTLS",
						"ServeHTML",
						"ServeAsset",
						"read",
						"fetch",
						"record",
						"credential":
						steps = append(steps, name+"."+operation)
					}
				case *ast.CaseClause:
					// The contract probe dispatches on URL.Path instead of using a mux.
					if name == "ServeHTTP" {
						for _, match := range expr.List {
							steps = append(steps, routeName(match))
						}
					}
				}
				return true
			})
		}
	}
	return steps, tests
}

func routeName(expr ast.Expr) string {
	switch route := expr.(type) {
	case *ast.Ident:
		return route.Name
	case *ast.BasicLit:
		value, _ := strconv.Unquote(route.Value)
		return strings.ReplaceAll(value, " ", ":")
	default:
		return "dynamic-route"
	}
}
