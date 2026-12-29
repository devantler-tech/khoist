package controller

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The oracle models a single selected port and two independent gates. It
// knows nothing about graph traversal, observed conditions or the queue.
type world struct {
	port                        string
	sourceDown, graph, deleting bool
}

func (w world) expected() (aggregate, source, graph string) {
	if w.deleting {
		return "ProductDeleting", "", ""
	}
	aggregate, source = "DependenciesReady", "SourceReady"
	if w.sourceDown {
		source = "SourceFeatureDisabled"
		aggregate = source
	}
	if w.graph {
		graph = w.port
		if graph == "DependenciesReady" {
			graph = "CompositionVerified"
		}
	}
	if !w.sourceDown {
		aggregate = w.port
	}
	return aggregate, source, graph
}

// A tiny API server with a single atomic status subresource. Both reads
// and writes copy objects. Mutating a read must never change persisted data.
type productAPI struct {
	client.Client
	world
	product, producer        *data.DataProduct
	totals                   readinessTotals
	fault                    string
	reads, attempts, commits int
}
type statusWriter struct {
	client.SubResourceWriter
	api *productAPI
}

var productsResource = schema.GroupResource{
	Group:    data.GroupVersion.Group,
	Resource: "dataproducts",
}

const modelDiagnostic = "https://private.invalid/?key=fictional"

func (s *productAPI) Get(
	_ context.Context,
	key client.ObjectKey,
	obj client.Object,
	_ ...client.GetOption,
) error {
	s.reads++
	p, ok := obj.(*data.DataProduct)
	if !ok {
		return fmt.Errorf("unexpected read of %T", obj)
	}
	switch key {
	case client.ObjectKeyFromObject(s.product):
		if s.fault == "primary timeout" {
			return apierrors.NewTimeoutError(modelDiagnostic, 1)
		}
		s.product.DeepCopyInto(p)
	case client.ObjectKeyFromObject(s.producer):
		s.producer.DeepCopyInto(p)
		switch s.port {
		case "DependencyNotFound":
			return apierrors.NewNotFound(productsResource, key.Name)
		case "DependencyUnavailable":
			return apierrors.NewForbidden(productsResource, key.Name, errors.New(modelDiagnostic))
		case "DependencyNotReady":
			p.Generation++
		case "OutputNotFound":
			p.Spec.Outputs = nil
		}
	default:
		return fmt.Errorf("unexpected read of %v", key)
	}
	return nil
}
func (s *productAPI) Status() client.SubResourceWriter { return statusWriter{api: s} }

func (w statusWriter) Update(
	_ context.Context,
	obj client.Object,
	_ ...client.SubResourceUpdateOption,
) error {
	s := w.api
	s.attempts++
	p, ok := obj.(*data.DataProduct)
	if !ok || p.ResourceVersion != s.product.ResourceVersion ||
		!reflect.DeepEqual(s.product.Spec, p.Spec) ||
		p.UID != s.product.UID {
		return errors.New("stale or invalid update")
	}
	switch s.fault {
	case "refuse":
		return apierrors.NewForbidden(productsResource, p.Name, errors.New(modelDiagnostic))
	case "stop before":
		return context.Canceled
	case "conflict":
		return apierrors.NewConflict(productsResource, p.Name, errors.New(modelDiagnostic))
	}
	s.commits++
	next := s.product.DeepCopy()
	p.Status.DeepCopyInto(&next.Status)
	next.ResourceVersion = strconv.Itoa(s.commits)
	s.totals.handler().OnUpdate(s.product, next)
	s.product = next
	if s.fault == "stop after" {
		return apierrors.NewTimeoutError(modelDiagnostic, 1)
	}
	return nil
}

func (s *productAPI) advance(action string) {
	s.fault = action
	s.reads, s.attempts = 0, 0
	p := s.product.DeepCopy()
	switch action {
	case "source":
		s.sourceDown = !s.sourceDown
	case "graph":
		s.graph = !s.graph
	case "delete":
		s.deleting = true
		now := metav1.Now()
		p.DeletionTimestamp = &now
	case "replace":
		s.deleting = false
		p.DeletionTimestamp = nil
		p.UID += "x"
		p.Status = data.DataProductStatus{}
	case "update":
		p.Generation++
		p.Spec.Description += "."
	case "clock forward", "clock back":
		// Restore a snapshot written before the host clock changed in either direction.
		offset := 24 * time.Hour
		if action == "clock forward" {
			offset = -offset
		}
		for i := range p.Status.Conditions {
			p.Status.Conditions[i].LastTransitionTime = metav1.NewTime(time.Now().Add(offset))
		}
	case "DependencyNotReady",
		"OutputNotFound",
		"DependencyNotFound",
		"DependencyUnavailable",
		"DependenciesReady":
		s.port = action
	}
	s.totals.handler().OnUpdate(s.product, p)
	s.product = p
}

// Recreate the reconciler for each step. Only the API state survives a crash.
func (s *productAPI) step(ctx context.Context, action string) error {
	s.advance(action)
	previous, commits := s.product, s.commits
	rec := events.NewFakeRecorder(8)
	r := &DataProductReconciler{
		Client: s, recorder: rec, SourceProvider: readySourceProvider{},
		CompositionEnabled:     func(context.Context) bool { return s.graph },
		SourcesEnabled:         func(context.Context) bool { return !s.sourceDown },
		EngineProvidersEnabled: func(context.Context) bool { return true },
	}
	result, err := r.Reconcile(
		ctx,
		ctrl.Request{NamespacedName: client.ObjectKeyFromObject(previous)},
	)
	changed := s.commits != commits
	observed := !s.deleting && (s.graph || !s.sourceDown)
	writeFailure := s.attempts > 0 &&
		(action == "refuse" || action == "stop before" || action == "stop after" || action == "conflict")
	wantErr := action == "primary timeout" || (observed && s.port == "DependencyUnavailable") ||
		writeFailure
	if (err != nil) != wantErr ||
		(err != nil && (!result.IsZero() || strings.Contains(err.Error(), "fictional"))) {
		return fmt.Errorf("retry or disclosure, want error %t, got %v %w", wantErr, result, err)
	}
	if err == nil && !s.deleting && result.RequeueAfter != DefaultObservationInterval {
		return errors.New("missing safety poll")
	}
	if s.reads > 2 || s.attempts > 1 ||
		(changed && reflect.DeepEqual(previous.Status, s.product.Status)) {
		return errors.New("duplicate read or publication")
	}
	if err := s.checkMetric(); err != nil {
		return err
	}
	if err := checkTransitions(previous, s.product, rec, changed && !writeFailure); err != nil {
		return err
	}
	if action == "primary timeout" || (writeFailure && action != "stop after") {
		if changed || s.product != previous {
			return errors.New("unaccepted update changed public state")
		}
		return nil
	}
	return s.checkObservation()
}

func (s *productAPI) checkObservation() error {
	aggregate, source, graph := s.expected()
	status := s.product.Status
	for kind, want := range map[string]string{
		data.ConditionReady: aggregate, data.ConditionSourceReady: source, data.ConditionCompositionReady: graph,
	} {
		c := meta.FindStatusCondition(status.Conditions, kind)
		if want == "" && c == nil {
			continue
		}
		healthy := want == "DependenciesReady" || want == "SourceReady" ||
			want == "CompositionVerified"
		if c == nil || c.Reason != want || (c.Status == metav1.ConditionTrue) != healthy ||
			c.Status == metav1.ConditionUnknown ||
			c.ObservedGeneration != s.product.Generation ||
			status.ObservedGeneration != s.product.Generation ||
			c.Message == "" ||
			strings.Contains(c.Message, "fictional") {
			return fmt.Errorf(
				"expected %s=%s at generation %d, got %+v",
				kind,
				want,
				s.product.Generation,
				c,
			)
		}
	}
	if graph == "" {
		if len(status.Inputs) != 0 {
			return errors.New("obsolete lineage")
		}
	} else if len(status.Inputs) != 1 || status.Inputs[0].Ready != (graph == "CompositionVerified") {
		return errors.New("partial or stale lineage")
	}
	return nil
}

func (s *productAPI) checkMetric() error {
	want := "unobserved"
	c := meta.FindStatusCondition(s.product.Status.Conditions, data.ConditionReady)
	switch {
	case s.deleting:
		want = "deleting"
	case c == nil:
	case c.ObservedGeneration != s.product.Generation:
		want = "stale"
	case c.Status == metav1.ConditionTrue:
		want = "ready"
	default:
		want = "not_ready"
	}
	for i, state := range readinessStates {
		n := int64(0)
		if state == want {
			n = 1
		}
		if s.totals.counts[i] != n {
			return fmt.Errorf("watch disagrees with stored status, want %s", want)
		}
	}
	return nil
}

func TestRecoveryModel(t *testing.T) {
	t.Parallel()
	seed := uint64(918)
	if value := os.Getenv("KHOIST_MODEL_SEED"); value != "" {
		parsed, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		seed = parsed
	}
	const sequences = 10_000
	actions := []string{
		"source",
		"graph",
		"delete",
		"replace",
		"update",
		"clock forward",
		"clock back",
		"refuse",
		"stop before",
		"stop after",
		"conflict",
		"primary timeout",
		"DependencyNotReady",
		"OutputNotFound",
		"DependencyNotFound",
		"DependencyUnavailable",
		"DependenciesReady",
		"poll",
	}
	t.Logf("KHOIST_MODEL_SEED=%d sequences=%d", seed, sequences)
	producer, consumer := readyCompositionPair(t)
	consumer.Spec.Inputs[0].Contract = nil
	declareSQLSource(t, consumer)
	for seq := range sequences {
		rng := rand.New(
			rand.NewPCG(seed, uint64(seq)),
		) // #nosec G404 -- deterministic replay of tests
		s := &productAPI{
			world:    world{port: "DependenciesReady", graph: seq%2 == 0},
			product:  consumer.DeepCopy(),
			producer: producer,
		}
		s.totals.handler().OnAdd(s.product, true)
		trace := make([]string, 0, 20)
		run := func(step string) {
			trace = append(trace, step)
			if err := s.step(t.Context(), step); err != nil {
				t.Fatalf("KHOIST_MODEL_SEED=%d sequence=%d steps=%v: %v", seed, seq, trace, err)
			}
		}
		run("poll")
		for range 12 {
			run(actions[rng.IntN(len(actions))])
		}
		// Remove the faults and poll twice. A deleted object can only recover
		// through a new incarnation. Other objects must heal without recreation.
		if s.deleting {
			run("replace")
		}
		if s.sourceDown {
			run("source")
		}
		run("DependenciesReady")
		commits := s.commits
		run("poll")
		if commits != s.commits {
			t.Fatalf("KHOIST_MODEL_SEED=%d sequence=%d repeated publication", seed, seq)
		}
	}
}

// Observe transitions, including independent recovery when another condition
// is still false. Losing a write acknowledgement must never announce success.
func checkTransitions(old, current *data.DataProduct, rec *events.FakeRecorder, ack bool) error {
	want := map[string]metav1.Condition{}
	if ack {
		for _, c := range current.Status.Conditions {
			prev := meta.FindStatusCondition(old.Status.Conditions, c.Type)
			if prev == nil || prev.Reason != c.Reason || prev.Status != c.Status ||
				prev.Message != c.Message {
				want[c.Reason] = c
			}
		}
	}
	for len(rec.Events) > 0 {
		event := <-rec.Events
		fields := strings.Fields(event)
		if len(fields) < 3 || strings.Contains(event, "fictional") {
			return errors.New("unsafe event")
		}
		c, ok := want[fields[1]]
		if !ok || (fields[0] == "Normal") != (c.Status == metav1.ConditionTrue) ||
			!strings.HasSuffix(event, c.Message) {
			return errors.New("duplicate, speculative or inconsistent event")
		}
		delete(want, c.Reason)
	}
	if len(want) != 0 {
		return fmt.Errorf("missing transition events for %v", want)
	}
	return nil
}
