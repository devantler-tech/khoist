package controller

import (
	"context"
	"fmt"
	"sync"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/cache"
	ctrl "sigs.k8s.io/controller-runtime"
	runtimeCache "sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// EnableReadinessDiagnostics attaches to the existing watch before the manager
// starts. A relist after restart reconstructs counts without replaying events.
func (r *DataProductReconciler) EnableReadinessDiagnostics(
	ctx context.Context,
	manager ctrl.Manager,
) error {
	informer, err := manager.GetCache().
		GetInformer(ctx, &data.DataProduct{}, runtimeCache.BlockUntilSynced(false))
	if err != nil {
		return fmt.Errorf("watch product status: %w", err)
	}
	totals := &readinessTotals{}
	if _, err := informer.AddEventHandler(totals.handler()); err != nil {
		return fmt.Errorf("watch readiness: %w", err)
	}
	if err := metrics.Registry.Register(totals); err != nil {
		return fmt.Errorf("register readiness metric: %w", err)
	}
	r.recorder = manager.GetEventRecorder("khoist.devantler.tech/controller")
	return nil
}

// Emit only after the status write succeeds. In particular, do not announce
// an optimistic update lost to another writer or a deleted object.
func (r *DataProductReconciler) reportTransitions(
	product *data.DataProduct,
	previous data.DataProductStatus,
) {
	if r.recorder == nil {
		return
	}
	sent := map[string]bool{}
	for _, kind := range []string{
		data.ConditionReady, data.ConditionSourceReady, data.ConditionCompositionReady,
		data.ConditionConnectorReady, data.ConditionContractsReady,
	} {
		c := meta.FindStatusCondition(product.Status.Conditions, kind)
		if c == nil || c.ObservedGeneration != product.Generation {
			continue
		}
		before := meta.FindStatusCondition(previous.Conditions, kind)
		if before != nil && before.Status == c.Status && before.Reason == c.Reason &&
			before.Message == c.Message {
			continue
		}
		if sent[c.Reason] {
			continue
		}
		sent[c.Reason] = true
		level := "Warning"
		if c.Status == metav1.ConditionTrue {
			level = "Normal"
		}
		r.recorder.Eventf(
			product,
			nil,
			level,
			c.Reason,
			"ObserveReadiness",
			"%s: %s",
			kind,
			c.Message,
		)
	}
}

// Keep fixed-cardinality counters for the watch, never names, URLs, messages
// or raw provider reasons. Take a consistent snapshot at each scrape.
var readinessMetric = prometheus.NewDesc(
	"khoist_dataproducts",
	"Data products by last observed aggregate readiness in the controller cache.",
	[]string{"state"},
	nil,
)

const (
	unobservedState = iota
	staleState
	readyState
	notReadyState
	deletingState
)

var readinessStates = [...]string{
	unobservedState: "unobserved", staleState: "stale", readyState: "ready",
	notReadyState: "not_ready", deletingState: "deleting",
}

type readinessTotals struct {
	mu     sync.Mutex
	counts [len(readinessStates)]int64
}

func (m *readinessTotals) Describe(ch chan<- *prometheus.Desc) { ch <- readinessMetric }
func (m *readinessTotals) Collect(ch chan<- prometheus.Metric) {
	m.mu.Lock()
	snapshot := m.counts
	m.mu.Unlock()
	for i, n := range snapshot {
		ch <- prometheus.MustNewConstMetric(readinessMetric, prometheus.GaugeValue, float64(n), readinessStates[i])
	}
}

func (m *readinessTotals) handler() cache.ResourceEventHandlerFuncs {
	return cache.ResourceEventHandlerFuncs{
		AddFunc:    func(current any) { m.change(nil, current) },
		UpdateFunc: m.change,
		DeleteFunc: func(old any) {
			if tombstone, ok := old.(cache.DeletedFinalStateUnknown); ok {
				old = tombstone.Obj
			}
			m.change(old, nil)
		},
	}
}

func (m *readinessTotals) change(old, current any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := old.(*data.DataProduct); ok {
		m.counts[readinessIndex(p)]--
	}
	if p, ok := current.(*data.DataProduct); ok {
		m.counts[readinessIndex(p)]++
	}
}

func readinessIndex(p *data.DataProduct) int {
	c := meta.FindStatusCondition(p.Status.Conditions, data.ConditionReady)
	switch {
	case !p.DeletionTimestamp.IsZero():
		return deletingState
	case c == nil:
		return unobservedState
	case c.ObservedGeneration != p.Generation:
		return staleState
	case c.Status == metav1.ConditionTrue:
		return readyState
	case c.Status == metav1.ConditionFalse:
		return notReadyState
	default:
		return unobservedState
	}
}
