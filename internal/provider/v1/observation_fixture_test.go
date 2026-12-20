package v1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	provisionerv1 "github.com/devantler-tech/khoist/internal/provisioner/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type observationResponse struct {
	path string
	body any
	code int
}

func startObservationServer(
	t *testing.T, source, publication observationResponse, failureMessage string,
) (string, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet {
			t.Errorf("unexpected provider write: %s", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		var response observationResponse
		switch r.URL.Path {
		case source.path:
			response = source
		case publication.path:
			if !strings.Contains(r.Header.Get("Accept"), "as=PartialObjectMetadata") {
				t.Error("Secret values requested")
				w.WriteHeader(http.StatusNotAcceptable)
				return
			}
			response = publication
		default:
			t.Errorf("unexpected discovery or resource read: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}

		if response.code != 0 {
			w.WriteHeader(response.code)
			response.body = map[string]any{
				"kind":       "Status",
				"apiVersion": "v1",
				"status":     "Failure",
				"reason":     "Failure",
				"code":       response.code,
				"message":    failureMessage,
			}
		}
		if err := json.NewEncoder(w).Encode(response.body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)

	return server.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(requests)
	}
}

func requireObservation(
	t *testing.T,
	got provisionerv1.Observation,
	reason, failureMessage string,
) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if got.Reason != reason || got.Ready != (reason == "SourceReady") ||
		strings.Contains(string(encoded), failureMessage) {
		t.Fatalf("observation=%s want %s", encoded, reason)
	}
}

func observationFixture(
	t *testing.T,
	sourceJSON, publication string,
) (*unstructured.Unstructured, *metav1.PartialObjectMetadata) {
	t.Helper()
	resource := &unstructured.Unstructured{}
	if err := resource.UnmarshalJSON([]byte(sourceJSON)); err != nil {
		t.Fatal(err)
	}
	secret := &metav1.PartialObjectMetadata{
		TypeMeta: metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"},
		ObjectMeta: metav1.ObjectMeta{
			Name:      publication,
			Namespace: resource.GetNamespace(),
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: resource.GetAPIVersion(),
				Kind:       resource.GetKind(),
				Name:       resource.GetName(),
				UID:        resource.GetUID(),
			}},
		},
	}
	return resource, secret
}
