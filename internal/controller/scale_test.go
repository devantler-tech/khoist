//go:build scale && linux

package controller

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
)

type scaleProcess struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *json.Decoder
	cpu    int64
}

func startScaleProcess(t *testing.T, api *scaleAPI, warm bool) *scaleProcess {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/proc/self/exe", "-test.run=^TestScaleWorker$")
	cmd.Env = append(
		os.Environ(),
		"KHOIST_SCALE_LOOPBACK="+api.URL,
		"KHOIST_SCALE_WARM="+strconv.FormatBool(warm),
	)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &scaleProcess{cmd: cmd, input: stdin, output: json.NewDecoder(stdout)}
	t.Cleanup(func() {
		if p.cmd.ProcessState == nil {
			p.stop(t)
		}
	})
	return p
}

func (p *scaleProcess) stop(t *testing.T) {
	t.Helper()
	if err := p.input.Close(); err != nil {
		t.Error(err)
	}
	if err := p.cmd.Wait(); err != nil {
		t.Error(err)
	}
}

func (p *scaleProcess) sample(t *testing.T, command string) scaleSample {
	t.Helper()
	if _, err := fmt.Fprintln(p.input, command); err != nil {
		t.Fatal(err)
	}
	var s scaleSample
	if err := p.output.Decode(&s); err != nil {
		t.Fatalf("worker stopped: %v", err)
	}
	return s
}

type scaleTrial struct {
	api        *scaleAPI
	count, run int
	worker     *scaleProcess
}

// All readiness checks refer to the current generation. For the change
// case both direct consumers must publish lineage for the new version too.
func scaleReady(p *data.DataProduct) bool {
	return p.Status.ObservedGeneration == p.Generation &&
		meta.IsStatusConditionTrue(p.Status.Conditions, data.ConditionReady)
}

func (s *scaleTrial) matches(phase string, m scaleSample) (int, bool) {
	total := len(s.api.products)
	ready := 0
	for _, p := range s.api.products {
		if scaleReady(p) {
			ready++
		}
	}
	switch phase {
	case "restart":
		return ready, ready == total && m.Seen == total && s.api.counts.Get >= total*14/10
	case "change":
		for _, i := range []int{7, 9} {
			status := s.api.products[fmt.Sprintf("product-%06d", i)].Status
			if len(status.Inputs) != 1 ||
				status.Inputs[0].ObservedGeneration != s.api.products["product-000000"].Generation {
				return ready, false
			}
		}
	case "shared_down":
		for i := range s.count {
			affected := i%10 == 0 || i%10 == 7 || i%10 == 9
			if scaleReady(s.api.products[fmt.Sprintf("product-%06d", i)]) == affected {
				return ready, false
			}
		}
	case "failing":
		bad := s.api.products["product-000006"]
		return ready, ready == total-1 && bad.Generation == bad.Status.ObservedGeneration &&
			!scaleReady(bad)
	case "delete":
		return ready, m.Deleted == min(s.count, 100) && ready == total
	}
	return ready, ready == total || phase == "shared_down"
}

func (s *scaleTrial) measure(t *testing.T, phase string, act func()) {
	t.Helper()
	a := s.api
	a.mu.Lock()
	a.counts = scaleCounts{}
	initialVersion := a.version
	started := time.Now()
	act()
	a.mu.Unlock()
	if phase == "outage" {
		time.Sleep(time.Minute)
		a.mu.Lock()
		a.refuse = false
		a.mu.Unlock()
	}
	var visible, quiet time.Time
	var prev scaleSample
	var last scaleCounts
	for {
		sample := s.worker.sample(t, "read")
		a.mu.Lock()
		ready, ok := s.matches(phase, sample)
		total, counts := len(a.products), a.counts
		// At startup include every add and both sides of each update.
		drained := true
		if phase == "cold" || phase == "restart" || phase == "failing" {
			drained = sample.Lists >= total+2*(a.version-initialVersion)
		}
		if phase == "failing" {
			drained = drained && a.misses >= 3
		}
		a.mu.Unlock()
		now := time.Now()
		if now.Sub(started) > 2*time.Minute {
			t.Fatalf(
				"%s timed out: ready %d/%d, cache %+v, HTTP %+v",
				phase,
				ready,
				total,
				sample,
				counts,
			)
		}
		if ok && visible.IsZero() {
			visible = now
		}
		// A status update also visits the watch mapper. Include that work in
		// request and CPU counts, without charging the quiet period to visibility.
		if !ok || !drained || sample.Gets != prev.Gets || sample.Lists != prev.Lists ||
			counts != last {
			quiet = now
		}
		prev, last = sample, counts
		if ok && drained && now.Sub(quiet) >= 200*time.Millisecond {
			if phase == "outage" && counts.Rejected == 0 {
				t.Fatal("no refused requests")
			}
			end := s.worker.sample(t, "reset")
			fmt.Printf(
				"SCALE\t%d\t%d\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n",
				s.count,
				s.run,
				phase,
				visible.Sub(started).Microseconds(),
				now.Sub(started).Microseconds(),
				end.CPU-s.worker.cpu,
				end.RSS,
				counts.Get,
				counts.List,
				counts.Watch,
				counts.Put,
				counts.Rejected,
				counts.Unchanged,
				end.Gets,
				end.Lists,
				end.Rows,
				ready,
				total,
			)
			s.worker.cpu = end.CPU
			return
		}
		wait := 10 * time.Millisecond
		if phase == "change" && visible.IsZero() {
			wait = time.Millisecond
		}
		time.Sleep(wait)
	}
}

// TestProductScale uses an isolated server, fresh managers and no kubeconfig.
// Only the warm stages shorten dependency polling to five seconds.
func TestProductScale(t *testing.T) {
	n, err := strconv.Atoi(os.Getenv("KHOIST_SCALE_COUNT"))
	if err != nil {
		t.Skip("use scripts/measure-scale.sh")
	}
	run, err := strconv.Atoi(os.Getenv("KHOIST_SCALE_RUN"))
	if err != nil || run < 1 || (n != 10 && n != 100 && n != 1000) {
		t.Fatal("invalid scale trial")
	}
	products, external := scaleFixtures(t, n)
	a := newScaleAPI(t, products, external)
	s := scaleTrial{api: a, count: n, run: run}
	s.measure(t, "cold", func() { s.worker = startScaleProcess(t, a, false) })
	s.measure(t, "change", func() { a.change(products[0].Name) })
	s.worker.stop(t)
	s.measure(t, "restart", func() { s.worker = startScaleProcess(t, a, true) })
	s.measure(t, "shared_down", func() { a.missing = external[0].GetName() })
	s.measure(t, "shared_up", func() { a.missing = "" })

	// Keep the watch open. A plain product has no normal safety poll and
	// must successfully retry its rejected status write after the minute.
	s.measure(t, "outage", func() {
		a.refuse = true
		a.change(products[8].Name)
	})
	s.measure(t, "delete", func() {
		for _, p := range products[max(0, n-100):] {
			a.remove(p.Name)
		}
	})
	s.worker.stop(t)

	// Use an entirely fresh inventory. The same connector stays missing
	// through the initial read, the status watch and another scheduled poll.
	a = newScaleAPI(t, products, external)
	s.api = a
	s.measure(t, "failing", func() {
		a.missing = products[6].Spec.Connector.ResourceRef.Name
		s.worker = startScaleProcess(t, a, true)
	})
	s.worker.stop(t)
}
