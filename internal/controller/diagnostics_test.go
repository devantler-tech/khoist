package controller

import (
	"context"
	"errors"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/internal/config"
	"github.com/devantler-tech/khoist/pkg/featureflag"
	"github.com/prometheus/client_golang/prometheus"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestReadinessDiagnosticsGate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value            string
		enabled, invalid bool
	}{{"", false, false}, {"false", false, false}, {"true", true, false}, {"invalid", false, true}} {
		t.Run(tc.value, func(t *testing.T) {
			t.Parallel()
			on, err := config.ReadinessDiagnosticsEnabled(tc.value)
			if on != tc.enabled || (err != nil) != tc.invalid {
				t.Fatalf("enabled=%t err=%v", on, err)
			}
			if tc.invalid {
				return
			}
			const flag = "readiness-diagnostics"
			flags, err := featureflag.NewClient(
				t.Name(),
				featureflag.NewProvider(map[string]bool{flag: on}),
			)
			if err != nil {
				t.Fatal(err)
			}
			p, _, _ := provisionedFixture()
			r, store := testProductReconciler(t, p)
			recorder := events.NewFakeRecorder(4)
			if featureflag.Enabled(t.Context(), flags, flag) {
				r.recorder = recorder
			}
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)}
			got := reconcileDependencyFixture(t, r, store, req)
			source := meta.FindStatusCondition(got.Status.Conditions, data.ConditionSourceReady)
			if (source != nil) != tc.enabled {
				t.Fatalf("unexpected legacy condition: %+v", source)
			}
			requireReadyCondition(t, got, metav1.ConditionFalse, "SourceFeatureDisabled")
			if tc.enabled {
				checkEvent(t, recorder, "Warning SourceFeatureDisabled")
			}
			r.SourcesEnabled = func(context.Context) bool { return true }
			r.SourceProvider = readySourceProvider{}
			got = reconcileDependencyFixture(t, r, store, req)
			requireReadyCondition(t, got, metav1.ConditionTrue, "DependenciesReady")
			if tc.enabled {
				checkEvent(t, recorder, "Normal DependenciesReady")
				checkEvent(t, recorder, "Normal SourceReady")
			}
			reconcileDependencyFixture(t, r, store, req)
			if len(recorder.Events) != 0 {
				t.Fatal("unexpected event on disabled or unchanged observation")
			}
		})
	}
}

func checkEvent(t *testing.T, recorder *events.FakeRecorder, want string) {
	t.Helper()
	select {
	case event := <-recorder.Events:
		if !strings.HasPrefix(event, want) || strings.Contains(event, "fictional") ||
			strings.Contains(event, "://") {
			t.Fatalf("unexpected or unsafe event for %s", want)
		}
	default:
		t.Fatalf("missing event %q", want)
	}
}

func TestReadinessMetricsFollowWatch(t *testing.T) {
	t.Parallel()
	totals := &readinessTotals{}
	registry := prometheus.NewRegistry()
	registry.MustRegister(totals)
	h := totals.handler()
	p := testProduct("sensitive-name")
	h.OnAdd(p, true)
	assertTotals(t, registry, "unobserved")
	for _, step := range []struct {
		state  string
		mutate func(*data.DataProduct)
	}{
		{"ready", markCompositionProducerReady},
		{"stale", func(p *data.DataProduct) { p.Generation++ }},
		{"not_ready", func(p *data.DataProduct) { setReadiness(p, metav1.ConditionFalse, "SourceUnavailable", "private") }},
		{"unobserved", func(p *data.DataProduct) { p.Status.Conditions[0].Status = metav1.ConditionUnknown }},
		{"ready", markCompositionProducerReady},
		{"deleting", func(p *data.DataProduct) { now := metav1.Now(); p.DeletionTimestamp = &now }},
	} {
		next := p.DeepCopy()
		step.mutate(next)
		h.OnUpdate(p, next)
		h.OnUpdate(next, next)
		assertTotals(t, registry, step.state)
		p = next
	}
	h.OnDelete(cache.DeletedFinalStateUnknown{Key: "products/sensitive-name", Obj: p})
	assertTotals(t, registry, "")
}

func assertTotals(t *testing.T, registry *prometheus.Registry, want string) {
	t.Helper()
	families, err := registry.Gather()
	if err != nil || len(families) != 1 || families[0].GetName() != "khoist_dataproducts" ||
		len(families[0].GetMetric()) != len(readinessStates) {
		t.Fatalf("unexpected scrape: %v %v", families, err)
	}
	seen := want == ""
	for _, metric := range families[0].GetMetric() {
		if len(metric.GetLabel()) != 1 || metric.GetLabel()[0].GetName() != "state" {
			t.Fatal("unexpected metric labels")
		}
		value := float64(0)
		if metric.GetLabel()[0].GetValue() == want {
			value = 1
			seen = true
		}
		if metric.GetGauge().GetValue() != value {
			t.Fatalf("metric disagrees with %q: %v", want, metric)
		}
	}
	if !seen {
		t.Fatalf("missing state %s", want)
	}
}

func TestNoSpeculativeEvents(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"denied", "conflict", "before commit", "after commit"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			p := testConsumerWithInput("missing", "query")
			r, store := testProductReconciler(t, p)
			recorder := events.NewFakeRecorder(4)
			r.recorder = recorder
			q := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)}
			resource := schema.GroupResource{
				Group:    data.GroupVersion.Group,
				Resource: "dataproducts",
			}
			cause := errors.New("fictional")
			writes := 0
			r.Client = interceptor.NewClient(
				store,
				interceptor.Funcs{
					SubResourceUpdate: func(ctx context.Context, s client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
						writes++
						switch stage {
						case "denied":
							return apierrors.NewForbidden(resource, p.Name, cause)
						case "conflict":
							return apierrors.NewConflict(resource, p.Name, cause)
						case "after commit":
							if err := s.SubResource(sub).Update(ctx, obj, opts...); err != nil {
								t.Fatal(err)
							}
						}
						return apierrors.NewTimeoutError(cause.Error(), 1)
					},
				},
			)
			_, err := r.Reconcile(t.Context(), q)
			if err == nil || strings.Contains(err.Error(), "fictional") || writes != 1 ||
				len(recorder.Events) != 0 {
				t.Fatal("failed write retried inline, leaked a diagnostic or announced success")
			}
			persisted := &data.DataProduct{}
			if err := store.Get(t.Context(), q.NamespacedName, persisted); err != nil {
				t.Fatal(err)
			}
			if (len(persisted.Status.Conditions) != 0) != (stage == "after commit") {
				t.Fatal("partial publication")
			}
			// Recreate the controller with only persisted state after a lost response.
			restarted := &DataProductReconciler{Client: store, recorder: recorder}
			got := reconcileDependencyFixture(t, restarted, store, q)
			requireReadyCondition(t, got, metav1.ConditionFalse, "DependencyNotFound")
			if stage == "after commit" {
				if got.ResourceVersion != persisted.ResourceVersion {
					t.Fatal("replayed committed write")
				}
			} else {
				checkEvent(t, recorder, "Warning DependencyNotFound")
			}
			if len(recorder.Events) != 0 {
				t.Fatal("replayed status event")
			}
		})
	}
}
