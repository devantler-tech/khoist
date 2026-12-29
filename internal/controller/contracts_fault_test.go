package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/internal/registry"
	"github.com/prometheus/client_golang/prometheus"
	appsv1 "k8s.io/api/apps/v1"
	apiextensions "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"
)

// TestSharedProbeRollout changes the target between two successful reads of
// the same Deployment. No generation of that probe certifies both contracts.
func TestSharedProbeRollout(t *testing.T) {
	t.Parallel()
	product, probe := contractFixture(t)
	second := product.Spec.Outputs[0]
	second.Name = "stream"
	second.ContractURL = "https://example.test/stream.json"
	product.Spec.Outputs = append(product.Spec.Outputs, second)
	check := product.Spec.ContractChecks[0]
	check.Output = second.Name
	product.Spec.ContractChecks = append(product.Spec.ContractChecks, check)
	r, store := connectorReconciler(t, product, probe)
	r.ContractsEnabled = func(context.Context) bool { return true }
	reads := 0
	r.ConnectorReader = afterRead(store, func(obj client.Object) error {
		reads++
		if d, ok := obj.(*appsv1.Deployment); ok && reads == 2 {
			d.Generation++
			d.Status.ObservedGeneration++
			d.Spec.Template.Spec.Containers[0].Env[0].Value = second.ContractURL
		}
		return nil
	})
	for _, state := range []struct {
		target string
		reason string
	}{
		{second.ContractURL, "ContractChecksInvalid"},
		{product.Spec.Outputs[0].ContractURL, "DependenciesReady"},
	} {
		reads = 0
		product.Spec.Outputs[1].ContractURL = state.target
		product.Generation++
		if err := store.Update(t.Context(), product); err != nil {
			t.Fatal(err)
		}
		reconcileProductAndReadStatus(t, r, store, product)
		condition := readyCondition(t, product)
		if condition.Reason != state.reason || reads != 1 ||
			(condition.Status == metav1.ConditionTrue) != (state.reason == "DependenciesReady") ||
			strings.Contains(condition.Message, "https://") {
			t.Fatalf(
				"shared probe: %+v reads=%d want %s from one snapshot",
				condition,
				reads,
				state.reason,
			)
		}
	}
}

// outputObservationPlan checks the test inventory against the shipped CRD.
// Each declared protocol must have a faulted slot, even if a future adapter
// still uses the same Deployment reader.
func outputObservationPlan(t *testing.T) []data.OutputProtocol {
	t.Helper()
	protocols := []data.OutputProtocol{
		data.ProtocolOpenAPI, data.ProtocolAsyncAPI, data.ProtocolGraphQL,
		data.ProtocolDCAT, data.ProtocolArrowFlight,
	}
	crd, err := os.ReadFile("../../config/crd/bases/data.devantler.tech_dataproducts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var definition apiextensions.CustomResourceDefinition
	if err := yaml.Unmarshal(crd, &definition); err != nil {
		t.Fatal(err)
	}
	spec := definition.Spec.Versions[0].Schema.OpenAPIV3Schema.Properties["spec"].Properties
	connector := spec["connector"].Properties
	probe := spec["contractChecks"].Items.Schema.Properties
	adapter := connector["adapter"].Enum
	if len(adapter) != 1 || string(adapter[0].Raw) != `"deployment/v1"` {
		t.Fatal("add each new connector adapter to the fault inventory")
	}
	for _, selection := range []apiextensions.JSONSchemaProps{connector["resourceRef"], probe["resourceRef"]} {
		kind := selection.Properties["kind"].Enum
		version := selection.Properties["apiVersion"].Enum
		if len(kind) != 1 || string(kind[0].Raw) != `"Deployment"` ||
			len(version) != 1 || string(version[0].Raw) != `"apps/v1"` {
			t.Fatal("add each new workload kind and version to the fault inventory")
		}
	}
	declared := spec["outputs"].Items.Schema.Properties["protocol"].Enum
	if len(declared) != len(protocols) {
		t.Fatal("add each new output protocol to the fault inventory")
	}
	for i, protocol := range protocols {
		if string(declared[i].Raw) != fmt.Sprintf("%q", protocol) {
			t.Fatalf("protocol %d: update fault inventory for %s", i, declared[i].Raw)
		}
	}
	count := spec["contractChecks"].MaxItems
	if count == nil || *count != 8 || len(protocols) > int(*count) {
		t.Fatal("update the contract observation fault inventory for the check limit")
	}
	return append(protocols, protocols[:int(*count)-len(protocols)]...)
}

// TestOutputObservationSteps fails each exact-name read in turn. Checks run in
// reverse output order to distinguish binding by name from binding by position.
func TestOutputObservationSteps(t *testing.T) {
	t.Parallel()
	product, connector := connectorFixture(t)
	_, probe := contractFixture(t)
	product.Spec.Outputs = nil
	steps := []*appsv1.Deployment{connector}
	for i, protocol := range outputObservationPlan(t) {
		name := fmt.Sprintf("output-%d", i)
		target := "https://example.test/contracts/" + name
		product.Spec.Outputs = append([]data.OutputPort{
			{
				Name:        name,
				Protocol:    protocol,
				URL:         "https://example.test/" + name,
				ContractURL: target,
			},
		}, product.Spec.Outputs...)
		d := probe.DeepCopy()
		d.Name = "private-probe-" + name
		d.Spec.Template.Spec.Containers[0].Env[0].Value = target
		steps = append(steps, d)
		ref := product.Spec.Connector.ResourceRef
		ref.Name = d.Name
		product.Spec.ContractChecks = append(
			product.Spec.ContractChecks,
			data.ContractCheck{Output: name, ResourceRef: ref},
		)
	}
	resource := appsv1.Resource("deployments")
	private := errors.New("https://private.invalid/?key=fictional")
	for _, fault := range []struct {
		name, reason string
		err          error
		mutate       func(*appsv1.Deployment)
	}{
		{"missing", "NotFound", apierrors.NewNotFound(resource, "private"), nil},
		{"denied", "AccessDenied", apierrors.NewForbidden(resource, "private", private), nil},
		{"conflict", "Unavailable", apierrors.NewConflict(resource, "private", private), nil},
		{"timeout", "Unavailable", context.DeadlineExceeded, nil},
		{"cut", "Unavailable", io.ErrUnexpectedEOF, nil},
		{"wrong-object", "Unavailable", nil, func(d *appsv1.Deployment) { d.Name = "private" }},
		{"deleting", "Deleting", nil, func(d *appsv1.Deployment) { now := metav1.Now(); d.DeletionTimestamp = &now }},
		{"old-generation", "StatusStale", nil, func(d *appsv1.Deployment) { d.Generation++ }},
		{"partial", "NotReady", nil, func(d *appsv1.Deployment) { d.Status.AvailableReplicas-- }},
		{"scaled-down", "ScaledToZero", nil, func(d *appsv1.Deployment) { *d.Spec.Replicas = 0 }},
	} {
		t.Run(fault.name, func(t *testing.T) {
			t.Parallel()
			p := product.DeepCopy()
			r, store := connectorReconciler(t, p)
			r.ContractsEnabled = func(context.Context) bool { return true }
			handler := registry.NewHandlerWithOptions(
				store,
				registry.HandlerOptions{DiscoveryEnabled: r.ContractsEnabled},
			)
			recorder := events.NewFakeRecorder(16)
			r.recorder = recorder
			totals := &readinessTotals{}
			metrics := prometheus.NewRegistry()
			metrics.MustRegister(totals)
			watch := totals.handler()
			watch.OnAdd(p, true)
			for slot := range steps {
				for poll, failed := range []bool{false, true, true, false} {
					before := p.DeepCopy()
					reader := &observationSteps{t: t, plan: steps, failAt: -1}
					if failed {
						reader.failAt, reader.err, reader.mutate = slot, fault.err, fault.mutate
					}
					r.ConnectorReader = reader
					result := reconcileProductAndReadStatus(t, r, store, p)
					want := len(steps)
					if failed && slot != 0 {
						want = slot + 1
					}
					if reader.reads != want || result.RequeueAfter != DefaultObservationInterval ||
						(poll == 2 && p.ResourceVersion != before.ResourceVersion) {
						t.Fatalf(
							"slot %d poll %d: reads=%d want=%d result=%v version=%s -> %s",
							slot,
							poll,
							reader.reads,
							want,
							result,
							before.ResourceVersion,
							p.ResourceVersion,
						)
					}
					verifyOutputObservation(t, p, handler, reader.failAt, fault.reason)
					watch.OnUpdate(before, p)
					if failed {
						assertTotals(t, metrics, "not_ready")
					} else {
						assertTotals(t, metrics, "ready")
					}
					switch {
					case poll == 0 && slot == 0:
						checkEvent(t, recorder, "Normal DependenciesReady")
						checkEvent(t, recorder, "Normal ConnectorReady")
						checkEvent(t, recorder, "Normal ContractsReady")
					case poll == 1:
						checkEvent(t, recorder, "Warning "+readyCondition(t, p).Reason)
					case poll == 3:
						checkEvent(t, recorder, "Normal DependenciesReady")
						if slot == 0 {
							checkEvent(t, recorder, "Normal ConnectorReady")
						} else {
							checkEvent(t, recorder, "Normal ContractsReady")
						}
					}
					if len(recorder.Events) != 0 {
						t.Fatalf("slot %d poll %d: duplicate or unexpected event", slot, poll)
					}
				}
			}
		})
	}
}

type observationSteps struct {
	t             *testing.T
	plan          []*appsv1.Deployment
	reads, failAt int
	err           error
	mutate        func(*appsv1.Deployment)
	probeDeadline time.Time
}

func (s *observationSteps) Get(
	ctx context.Context,
	key client.ObjectKey,
	obj client.Object,
	_ ...client.GetOption,
) error {
	index := s.reads
	s.reads++
	out, ok := obj.(*appsv1.Deployment)
	if !ok || index >= len(s.plan) || key != client.ObjectKeyFromObject(s.plan[index]) {
		s.t.Fatalf("unexpected step %d: GET %T %v", index, obj, key)
	}
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 5*time.Second || ctx.Err() != nil {
		s.t.Fatalf("unbounded or expired GET at step %d", index)
	}
	if index == 1 {
		s.probeDeadline = deadline
	} else if index > 1 && !s.probeDeadline.Equal(deadline) {
		s.t.Fatal("probes did not share one deadline")
	}
	s.plan[index].DeepCopyInto(out)
	if index == s.failAt {
		if s.mutate != nil {
			s.mutate(out)
		}
		return s.err
	}
	return nil
}

func (s *observationSteps) List(context.Context, client.ObjectList, ...client.ListOption) error {
	s.t.Fatal("unexpected list during named observation")
	return nil
}

func verifyOutputObservation(
	t *testing.T,
	product *data.DataProduct,
	handler http.Handler,
	failed int,
	reason string,
) {
	t.Helper()
	aggregate := readyCondition(t, product)
	want := "DependenciesReady"
	if failed == 0 {
		want = "Connector" + reason
	} else if failed > 0 {
		want = "ContractProbe" + reason
		if !strings.Contains(aggregate.Message, product.Spec.ContractChecks[failed-1].Output) {
			t.Fatalf("failure did not identify selected output: %+v", aggregate)
		}
	}
	expected := metav1.ConditionTrue
	if failed >= 0 {
		expected = metav1.ConditionFalse
	}
	if aggregate.Reason != want || aggregate.Status != expected ||
		aggregate.ObservedGeneration != product.Generation || aggregate.Message == "" || strings.Contains(aggregate.Message, "private") {
		t.Fatalf("step %d: %+v want %s", failed, aggregate, want)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(
		response,
		httptest.NewRequestWithContext(
			t.Context(),
			http.MethodGet,
			"/api/v2/products/products/export",
			nil,
		),
	)
	var descriptor struct {
		Ready  bool
		Health map[string]struct{ State string }
	}
	if response.Code != http.StatusOK ||
		json.Unmarshal(response.Body.Bytes(), &descriptor) != nil ||
		descriptor.Ready != (failed < 0) ||
		strings.Contains(response.Body.String(), "private") {
		t.Fatalf("step %d: unexpected registry response (HTTP %d)", failed, response.Code)
	}
	for dimension, status := range map[string]struct {
		condition string
		blocked   bool
	}{"connector": {data.ConditionConnectorReady, failed == 0}, "contracts": {data.ConditionContractsReady, failed > 0}} {
		condition := meta.FindStatusCondition(product.Status.Conditions, status.condition)
		state := "ready"
		expected = metav1.ConditionTrue
		if status.blocked {
			state = "not-ready"
			expected = metav1.ConditionFalse
		}
		if condition == nil || condition.ObservedGeneration != product.Generation ||
			condition.Status != expected ||
			(status.blocked && condition.Reason != want) || descriptor.Health[dimension].State != state ||
			strings.Contains(condition.Message, "private") {
			t.Fatalf(
				"step %d, %s: %+v registry=%+v",
				failed,
				dimension,
				condition,
				descriptor.Health[dimension],
			)
		}
	}
}

// afterRead lets a test change or refuse an object right after a successful read.
func afterRead(store client.WithWatch, change func(client.Object) error) client.WithWatch {
	return interceptor.NewClient(store, interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if err := c.Get(ctx, key, obj, opts...); err != nil {
				return err
			}
			return change(obj)
		},
	})
}
