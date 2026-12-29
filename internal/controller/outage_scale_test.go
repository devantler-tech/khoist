//go:build scale && linux

package controller

import (
	"bytes"
	"fmt"
	"os"
	"runtime/pprof"
	"sync/atomic"
	"testing"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type scaleLogLines struct{ n atomic.Int64 }

func (w *scaleLogLines) Write(p []byte) (int, error) {
	w.n.Add(int64(bytes.Count(p, []byte("\n"))))
	return len(p), nil
}

// profileScaleWorker starts sampling only once the parent has warmed the
// manager. Keep fixture creation, the server and recovery out of the samples.
func profileScaleWorker(t *testing.T, command string) {
	t.Helper()
	switch command {
	case "profile":
		f, err := os.OpenFile("refusal.pprof", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := f.Close(); err != nil {
				t.Error(err)
			}
		})
		if err := pprof.StartCPUProfile(f); err != nil {
			t.Fatal(err)
		}
	case "finish":
		pprof.StopCPUProfile()
	}
}

// TestOutageScale uses the same 1,000-product mix and five-second observation
// interval as TestProductScale. Start from the last successful status.
func TestOutageScale(t *testing.T) {
	duration, err := time.ParseDuration(os.Getenv("KHOIST_REFUSAL"))
	if err != nil {
		t.Skip("set KHOIST_REFUSAL=1m or 10m and run in a fresh directory")
	}
	const n = 1000
	products, external := scaleFixtures(t, n)
	r, _ := scaleReconciler(t, products, external)
	for _, p := range products {
		req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)}
		p.Status = reconcileDependencyFixture(t, r, r.Client, req).Status
		if !scaleReady(p) {
			t.Fatalf("%s not ready", p.Name)
		}
	}
	a := newScaleAPI(t, products, external)
	s := scaleTrial{api: a, count: n}
	s.measure(t, "restart", func() { s.worker = startScaleProcess(t, a, true) })
	a.mu.Lock()
	a.counts = scaleCounts{}
	a.refuse = true
	start := s.worker.sample(t, "profile")
	a.change(products[8].Name)
	a.mu.Unlock()
	started := time.Now()
	time.Sleep(duration)
	a.mu.Lock()
	end := s.worker.sample(t, "finish")
	elapsed := time.Since(started)
	refused := a.counts
	a.counts = scaleCounts{}
	a.refuse = false
	restored := time.Now()
	paths := map[string]bool{}
	var calls []time.Duration
	var peak, first int
	a.onRequest = func(route string) {
		if _, ok := a.external[route]; ok {
			paths[route] = true
		}
		now := time.Since(restored)
		calls = append(calls, now)
		for now-calls[first] >= 100*time.Millisecond {
			first++
		}
		peak = max(peak, len(calls)-first)
	}
	a.mu.Unlock()
	fmt.Printf(
		"REFUSAL\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n",
		elapsed.Microseconds(),
		end.CPU-start.CPU,
		end.RSS,
		refused.Get,
		refused.Put,
		refused.List,
		refused.Watch,
		refused.Rejected,
		end.Gets-start.Gets,
		end.Lists-start.Lists,
		end.Rows-start.Rows,
	)
	if refused.Rejected == 0 {
		t.Fatal("no API requests refused")
	}
	fmt.Printf("LOGS\t%d\n", end.Logs-start.Logs)
	for {
		time.Sleep(10 * time.Millisecond)
		a.mu.Lock()
		counts := a.counts
		ready := scaleReady(a.products[products[8].Name]) && len(paths) == len(a.external)
		seen, burst := len(paths), peak
		a.mu.Unlock()
		if ready && counts.Get >= n*14/10 {
			fmt.Printf(
				"RESTORED\t%d\t%d\t%d\t%d\t%d\n",
				time.Since(restored).Microseconds(),
				counts.Get,
				counts.Put,
				seen,
				burst,
			)
			break
		}
		if time.Since(restored) > 2*time.Minute {
			t.Fatalf("recovery incomplete: %v", counts)
		}
	}
	s.worker.stop(t)
}
