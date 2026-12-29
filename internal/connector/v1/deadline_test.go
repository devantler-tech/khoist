package v1

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
)

// pendingDeadline models the interval after the deadline and before the
// parent's timer callback closes Done. The test controls both independently.
type pendingDeadline struct {
	context.Context
	at time.Time
}

func (d pendingDeadline) Deadline() (time.Time, bool) { return d.at, true }

// TestDeploymentDeadlineBoundary uses the virtual clock to finish a healthy
// read exactly at expiry, before the timer callback runs.
func TestDeploymentDeadlineBoundary(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"Connector", "ContractProbe"} {
		for _, boundary := range []string{"cancelled-before", "at-deadline"} {
			t.Run(prefix+"/"+boundary, func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					parent, cancel := context.WithCancel(t.Context())
					defer cancel()
					ctx := pendingDeadline{Context: parent, at: time.Now().Add(time.Second)}
					wantReads := 1
					if boundary == "cancelled-before" {
						cancel()
						wantReads = 0
					}
					reads := 0
					d := Deployment{
						Reader: completedDeploymentReader{finish: func(read context.Context) {
							reads++
							deadline, ok := read.Deadline()
							if !ok || !deadline.Equal(ctx.at) {
								t.Fatal("lost the caller's shorter deadline")
							}
							time.Sleep(time.Until(deadline))
						}},
					}
					ref := data.ConnectorResourceReference{
						APIVersion: "apps/v1",
						Kind:       "Deployment",
						Name:       "probe",
					}
					var got Observation
					if prefix == "Connector" {
						got = d.Observe(
							ctx,
							"products",
							data.Connector{Adapter: "deployment/v1", ResourceRef: ref},
						)
					} else {
						got = d.ObserveContract(ctx, "products", ref, "https://example.test/schema")
					}
					if got.Ready || got.Reason != prefix+"Unavailable" || reads != wantReads {
						t.Fatalf("expired observation: %+v reads=%d want=%d", got, reads, wantReads)
					}
				})
			})
		}
	}
}
