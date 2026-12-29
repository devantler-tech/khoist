package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TestSourceReadFailures requires an actionable, stable account of which
// object could not be read, even if an interrupted response filled the target.
func TestSourceReadFailures(t *testing.T) {
	t.Parallel()
	detail := "https://user:" + privateMarker + "@example.invalid"
	res := schema.GroupResource{Group: "database.example.org", Resource: "databases"}
	for _, profile := range sourceProfiles() {
		for _, step := range []string{sourceGET, publicationGET} {
			for _, tc := range []struct {
				name, reason, cause string
				err                 error
			}{
				{"forbidden", "SourceAccessDenied", "access", apierrors.NewForbidden(res, "db", errors.New(detail))},
				{"unauthorized", "SourceAccessDenied", "access", apierrors.NewUnauthorized(detail)},
				{"conflict", "SourceUnavailable", "conflict", apierrors.NewConflict(res, "db", errors.New(detail))},
				{"timeout", "SourceUnavailable", "timed out", apierrors.NewTimeoutError(detail, 1)},
				{"deadline", "SourceUnavailable", "timed out", fmt.Errorf("%s: %w", detail, context.DeadlineExceeded)},
				{"interrupted", "SourceUnavailable", "interrupted", fmt.Errorf("%s: %w", detail, io.ErrUnexpectedEOF)},
				{"throttled", "SourceUnavailable", "rate limit", apierrors.NewTooManyRequests(detail, 1)},
				{"format", "SourceUnavailable", "format", apierrors.NewGenericServerResponse(406, "get", res, "db", detail, 0, false)},
				{"unavailable", "SourceUnavailable", "API", apierrors.NewServiceUnavailable(detail)},
			} {
				t.Run(profile+"/"+step+"/"+tc.name, func(t *testing.T) {
					t.Parallel()
					failed := exerciseSource(t, profile, t.Context(), sourceFault{
						step: step, reason: tc.reason,
						read: func(context.Context, client.Object) error { return tc.err },
					})
					target := "the source"
					if step == publicationGET {
						target = "the connection Secret metadata"
					}
					if !strings.Contains(failed.Message, tc.cause) ||
						!strings.Contains(failed.Message, target) {
						t.Fatalf("message must identify %q and %q", target, tc.cause)
					}
				})
			}
		}
	}
}

// TestInterruptedSourceRead closes a loopback response after half its declared
// length, exercising client-go's wrapping of errors from the response body.
func TestInterruptedSourceRead(t *testing.T) {
	t.Parallel()
	eachCNPGRead(t, func(
		t *testing.T,
		step string,
		resource *unstructured.Unstructured,
		publication *metav1.PartialObjectMetadata,
	) {
		t.Helper()
		var cut atomic.Bool
		server := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var reply client.Object
				var current string
				switch r.URL.Path {
				case "/apis/postgresql.cnpg.io/v1/namespaces/products/clusters/warehouse":
					reply, current = resource, sourceGET
				case "/api/v1/namespaces/products/secrets/warehouse-app":
					if r.Header.Get("Accept") != metadataOnlyAccept {
						t.Error("expected metadata only")
					}
					reply, current = publication, publicationGET
				default:
					t.Error("unexpected API request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				body, err := json.Marshal(reply)
				if err != nil {
					t.Error(err)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				if current == step && cut.Load() {
					body = body[:len(body)/2]
				}
				if _, err := w.Write(body); err != nil {
					t.Error(err)
				}
			}),
		)
		t.Cleanup(server.Close)
		registry := Registry{Reader: engineReader(t, server.URL)}
		for _, interrupted := range []bool{false, true, false} {
			cut.Store(interrupted)
			got := registry.Observe(t.Context(), "products", cnpgSource())
			if !interrupted {
				requireObservation(t, got, "SourceReady", privateMarker)
				continue
			}
			requireObservation(t, got, "SourceUnavailable", privateMarker)
			if !strings.Contains(got.Message, "interrupted") {
				t.Fatal("lost the cause of the incomplete response")
			}
		}
	})
}
