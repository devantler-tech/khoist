package v1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	datav1alpha1 "github.com/devantler-tech/khoist/api/v1alpha1"
	provisionerv1 "github.com/devantler-tech/khoist/internal/provisioner/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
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

// requireFreshObservations observes twice, requires the same safe result each time and returns the API requests.
// A ready result must read the source and its publication again on every observation.
func requireFreshObservations(
	t *testing.T,
	selection datav1alpha1.ProvisionedSource,
	source, publication observationResponse,
	reason, failureMessage string,
) []string {
	t.Helper()
	host, recordedRequests := startObservationServer(t, source, publication, failureMessage)
	registry := &Registry{Reader: engineReader(t, host)}
	for range 2 {
		requireObservation(
			t,
			registry.Observe(t.Context(), "products", selection),
			reason,
			failureMessage,
		)
	}
	requests := recordedRequests()
	if reason == "SourceReady" && len(requests) != 4 {
		t.Fatalf("reads are not fresh: %v", requests)
	}
	return requests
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

// deleteSource marks the operator resource as being deleted.
func deleteSource(source *unstructured.Unstructured, _ *metav1.PartialObjectMetadata) {
	now := metav1.Now()
	source.SetDeletionTimestamp(&now)
}

// deletePublication marks the application Secret as being deleted.
func deletePublication(_ *unstructured.Unstructured, secret *metav1.PartialObjectMetadata) {
	now := metav1.Now()
	secret.SetDeletionTimestamp(&now)
}

// engineReader exercises real HTTP encoding and metadata negotiation with fixed fixture API mappings.
func engineReader(t *testing.T, host string) client.Reader {
	t.Helper()
	reader, err := NewEngineReader(&rest.Config{Host: host})
	if err != nil {
		t.Fatal(err)
	}
	return reader
}

// sourceField changes one field of the operator resource while preserving the rest of the valid fixture.
func sourceField(
	value any,
	fields ...string,
) func(*unstructured.Unstructured, *metav1.PartialObjectMetadata) {
	return func(source *unstructured.Unstructured, _ *metav1.PartialObjectMetadata) {
		_ = unstructured.SetNestedField(source.Object, value, fields...)
	}
}

// observeProduct performs one observation through the production registry and reader.
func observeProduct(
	t *testing.T,
	host string,
	source datav1alpha1.ProvisionedSource,
) provisionerv1.Observation {
	t.Helper()
	return (&Registry{Reader: engineReader(t, host)}).Observe(t.Context(), "products", source)
}

// requireObservationDeadline observes an API that never answers and requires the caller's deadline to end it.
func requireObservationDeadline(
	t *testing.T,
	host string,
	source datav1alpha1.ProvisionedSource,
) {
	t.Helper()
	registry := &Registry{Reader: engineReader(t, host)}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	started := time.Now()
	got := registry.Observe(ctx, "products", source)
	if got.Ready || got.Reason != "SourceUnavailable" || time.Since(started) > time.Second {
		t.Fatalf("deadline=%+v elapsed=%s", got, time.Since(started))
	}
}

// requireSharedReadDeadline blocks the source read, then only the publication read, under one deadline.
func requireSharedReadDeadline(
	t *testing.T,
	sourcePath string,
	resource *unstructured.Unstructured,
	source datav1alpha1.ProvisionedSource,
) {
	t.Helper()
	for _, blockSecret := range []bool{false, true} {
		t.Run(
			map[bool]string{false: "source", true: "publication"}[blockSecret],
			func(t *testing.T) {
				t.Parallel()
				server := httptest.NewServer(
					http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if blockSecret && r.URL.Path == sourcePath {
							w.Header().Set("Content-Type", "application/json")
							_ = json.NewEncoder(w).Encode(resource)
							return
						}
						<-r.Context().Done()
					}),
				)
				t.Cleanup(server.Close)
				requireObservationDeadline(t, server.URL, source)
			},
		)
	}
}
