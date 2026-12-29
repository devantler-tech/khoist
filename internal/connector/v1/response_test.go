package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TestDeploymentResponses observes the same named workload before, during and
// after each fault through the real uncached reader. A failure must invalidate
// the previous success, even if the API returned a complete, healthy Deployment.
func TestDeploymentResponses(t *testing.T) {
	t.Parallel()
	workload := &appsv1.Deployment{}
	key := client.ObjectKey{Namespace: "products", Name: "probe"}
	fixture := completedDeploymentReader{finish: func(context.Context) {}}
	if err := fixture.Get(t.Context(), key, workload); err != nil {
		t.Fatal(err)
	}
	workload.TypeMeta = metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"}
	workload.UID = "first"

	for _, fault := range []struct {
		name   string
		code   int32
		change func(*appsv1.Deployment)
		reason string
	}{
		{"wrong-name", 200, func(d *appsv1.Deployment) { d.Name = "private-other" }, "Unavailable"},
		{"wrong-namespace", 200, func(d *appsv1.Deployment) { d.Namespace = "private-other" }, "Unavailable"},
		{"missing-name", 200, func(d *appsv1.Deployment) { d.Name = "" }, "Unavailable"},
		{"missing-namespace", 200, func(d *appsv1.Deployment) { d.Namespace = "" }, "Unavailable"},
		{"deleting", 200, func(d *appsv1.Deployment) { now := metav1.Now(); d.DeletionTimestamp = &now }, "Deleting"},
		{"truncated", 200, nil, "Unavailable"},
		{"unauthenticated", 401, nil, "AccessDenied"},
		{"forbidden", 403, nil, "AccessDenied"},
		{"gone", 404, nil, "NotFound"},
		{"conflict", 409, nil, "Unavailable"},
		{"throttled", 429, nil, "Unavailable"},
		{"outage", 503, nil, "Unavailable"},
		{"timeout", 504, nil, "Unavailable"},
	} {
		for _, prefix := range []string{"Connector", "ContractProbe"} {
			t.Run(prefix+"/"+fault.name, func(t *testing.T) {
				t.Parallel()
				var reads atomic.Int32
				server := httptest.NewServer(
					http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.Method != http.MethodGet ||
							r.URL.Path != "/apis/apps/v1/namespaces/products/deployments/probe" {
							t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
							w.WriteHeader(http.StatusBadRequest)
							return
						}
						w.Header().Set("Content-Type", "application/json")
						d := workload.DeepCopy()
						switch reads.Add(1) {
						case 2:
							if fault.change == nil {
								if fault.code == http.StatusOK {
									w.Header().Set("Content-Length", "4096")
									_, _ = w.Write(
										[]byte(`{"metadata":{"name":"private-truncated"`),
									)
								} else {
									w.WriteHeader(int(fault.code))
									_ = json.NewEncoder(w).Encode(metav1.Status{
										TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
										Status:   metav1.StatusFailure,
										Message:  "https://private.invalid/?key=fake",
										Code:     fault.code,
									})
								}
								return
							}
							fault.change(d)
						case 3:
							d.UID = "replacement"
						}
						if err := json.NewEncoder(w).Encode(d); err != nil {
							t.Error(err)
						}
					}),
				)
				defer server.Close()
				reader, err := NewDeploymentReader(&rest.Config{Host: server.URL})
				if err != nil {
					t.Fatal(err)
				}
				observer := Deployment{Reader: reader}
				ref := data.ConnectorResourceReference{
					APIVersion: "apps/v1",
					Kind:       "Deployment",
					Name:       key.Name,
				}
				for i, reason := range []string{"Ready", fault.reason, "Ready"} {
					var got Observation
					if prefix == "Connector" {
						got = observer.Observe(
							t.Context(),
							key.Namespace,
							data.Connector{Adapter: "deployment/v1", ResourceRef: ref},
						)
					} else {
						got = observer.ObserveContract(
							t.Context(),
							key.Namespace,
							ref,
							"https://example.test/schema",
						)
					}
					if got.Reason != prefix+reason || got.Ready != (reason == "Ready") ||
						got.Message == "" || strings.Contains(got.Message, "private") || int(reads.Load()) != i+1 {
						t.Fatalf(
							"poll %d: %+v, reads=%d; want %s and one fresh GET per poll",
							i+1,
							got,
							reads.Load(),
							prefix+reason,
						)
					}
				}
			})
		}
	}
}
