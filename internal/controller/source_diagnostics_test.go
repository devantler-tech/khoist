package controller

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/tests/source/fixtures"
	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// TestSourceDiagnostics sends real provider results through the enabled
// diagnostics path. Deliver the persisted product to the watch after each poll.
func TestSourceDiagnostics(t *testing.T) {
	t.Parallel()
	for _, profile := range []string{"crossplane", "sql", "document", "graph", "hybrid-document", "hybrid-graph"} {
		t.Run(profile, func(t *testing.T) {
			t.Parallel()
			product, resource, secret := diagnosticSource(t, profile)
			r, store := provisionedReconciler(t, product, resource, secret)
			watch, ok := store.(client.WithWatch)
			if !ok {
				t.Fatal("expected watchable fixture client")
			}
			r.EngineProvidersEnabled = func(context.Context) bool { return true }
			recorder := events.NewFakeRecorder(8)
			r.recorder = recorder
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(product)}
			totals := &readinessTotals{}
			registry := prometheus.NewRegistry()
			registry.MustRegister(totals)
			handler := totals.handler()
			handler.OnAdd(product, true)
			previous := product
			poll := func(want string) {
				t.Helper()
				got := reconcileDependencyFixture(t, r, store, req)
				handler.OnUpdate(previous, got)
				previous = got
				source := meta.FindStatusCondition(got.Status.Conditions, data.ConditionSourceReady)
				if source == nil || source.ObservedGeneration != got.Generation ||
					source.Reason != want ||
					strings.Contains(source.Message, "fictional") ||
					strings.Contains(source.Message, "://") {
					t.Fatalf("missing, stale or unsafe source condition, want %s", want)
				}
				if want == "SourceReady" {
					requireReadyCondition(t, got, metav1.ConditionTrue, "DependenciesReady")
					if source.Status != metav1.ConditionTrue {
						t.Fatal("source did not recover")
					}
					checkEvent(t, recorder, "Normal DependenciesReady")
					checkEvent(t, recorder, "Normal SourceReady")
					assertTotals(t, registry, "ready")
				} else {
					ready := requireReadyCondition(t, got, metav1.ConditionFalse, want)
					if source.Status != metav1.ConditionFalse || source.Message != ready.Message {
						t.Fatal("source and aggregate readiness disagree")
					}
					checkEvent(t, recorder, "Warning "+want+" Ready: "+source.Message)
					assertTotals(t, registry, "not_ready")
				}
				repeat := reconcileDependencyFixture(t, r, store, req)
				if repeat.ResourceVersion != got.ResourceVersion || len(recorder.Events) != 0 {
					t.Fatal("repeated status write or event on a steady observation")
				}
			}
			poll("SourceReady")
			for _, fault := range []struct{ name, source, publication string }{
				{"missing", "SourceNotFound", "ConnectionNotPublished"},
				{"denied", "SourceAccessDenied", "SourceAccessDenied"},
				{"timeout", "SourceUnavailable", "SourceUnavailable"},
				{"conflict", "SourceUnavailable", "SourceUnavailable"},
				{"interrupted", "SourceUnavailable", "SourceUnavailable"},
				{"wrong identity", "SourceUnavailable", "SourceUnavailable"},
				{"deleting", "SourceDeleting", "ConnectionNotPublished"},
				{"stale", "SourceNotReady", "ConnectionOwnerMismatch"},
			} {
				for publication, reason := range []string{fault.source, fault.publication} {
					r.SourceReader = interceptor.NewClient(watch, interceptor.Funcs{
						Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
							if err := c.Get(ctx, key, obj, opts...); err != nil {
								return err
							}
							_, metadata := obj.(*metav1.PartialObjectMetadata)
							if metadata != (publication == 1) {
								return nil
							}
							return failSourceRead(t, obj, fault.name)
						},
					})
					poll(reason)
					r.SourceReader = store
					poll("SourceReady")
				}
			}
		})
	}
}

func failSourceRead(t *testing.T, obj client.Object, fault string) error {
	t.Helper()
	group := schema.GroupResource{Resource: "databases"}
	const detail = "https://example.invalid/read?access=fictional"
	switch fault {
	case "missing":
		return apierrors.NewNotFound(group, "fictional")
	case "denied":
		return apierrors.NewForbidden(group, "fictional", errors.New(detail))
	case "timeout":
		return apierrors.NewTimeoutError(detail, 1)
	case "conflict":
		return apierrors.NewConflict(group, "fictional", errors.New(detail))
	case "interrupted":
		return io.ErrUnexpectedEOF
	case "wrong identity":
		obj.SetNamespace("other")
	case "deleting":
		now := metav1.Now()
		obj.SetDeletionTimestamp(&now)
	case "stale":
		switch o := obj.(type) {
		case *metav1.PartialObjectMetadata:
			o.OwnerReferences[0].UID = "previous"
		case *unstructured.Unstructured:
			if o.GetKind() == "ArangoDeployment" {
				return unstructured.SetNestedField(o.Object, "old", "status", "appliedVersion")
			}
			return unstructured.SetNestedField(o.Object, int64(2), "status", "observedGeneration")
		}
	default:
		t.Fatalf("unrecognized fault %q", fault)
	}
	return nil
}

// diagnosticSource supplies healthy operator declarations and only publication
// metadata. A fake storage client handles the product status subresource.
func diagnosticSource(
	t *testing.T,
	profile string,
) (*data.DataProduct, *unstructured.Unstructured, *corev1.Secret) {
	t.Helper()
	p, resource, secret := provisionedFixture()
	secret.Data = nil
	if profile == "crossplane" {
		return p, resource, secret
	}
	source := p.Spec.Source
	engine := &data.EngineSelection{
		APIVersion: "engine-provider/v1",
		Type:       profile,
		Provider:   "native",
	}
	source.Engine = engine
	secret.Name = "warehouse-reader"
	switch profile {
	case "graph":
		source.Adapter = "arangodb/v1"
		resource, secret.ObjectMeta = fixtures.ArangoPublication(t)
	case "document":
		source.Adapter = "percona-mongodb/v1"
		resource.SetAPIVersion("psmdb.percona.com/v1")
		resource.SetKind("PerconaServerMongoDB")
		resource.Object["spec"] = map[string]any{
			"crVersion": "1.23.0",
			"replsets":  []any{map[string]any{"name": "rs0", "size": int64(1)}},
			"users": []any{map[string]any{
				"name": "reader", "db": "admin",
				"passwordSecretRef": map[string]any{"name": secret.Name},
				"roles":             []any{map[string]any{"name": "read", "db": "catalog"}},
			}},
		}
		resource.Object["status"] = map[string]any{
			"state": "ready",
			"size":  int64(1),
			"ready": int64(1),
		}
	case "sql", "hybrid-document", "hybrid-graph":
		source.Adapter = "cnpg/v1"
		resource.SetAPIVersion("postgresql.cnpg.io/v1")
		resource.SetKind("Cluster")
		spec := map[string]any{"instances": int64(1)}
		status := map[string]any{
			"instances":      int64(1),
			"readyInstances": int64(1),
			"currentPrimary": "warehouse-1",
			"targetPrimary":  "warehouse-1",
			"conditions":     []any{map[string]any{"type": "Ready", "status": "True"}},
		}
		resource.Object["spec"], resource.Object["status"] = spec, status
		if profile == "sql" {
			secret.Name = "warehouse-app"
			break
		}
		source.Adapter = "cnpg-hybrid/v1"
		engine.Provider, engine.Type = "cnpg-hybrid", strings.TrimPrefix(profile, "hybrid-")
		const image = "ghcr.io/devantler-tech/data-product-controller-postgresql-age:17.11-age1.7.0-dpc1.16.0@sha256:0b6e2d75d5551586570979d767a28b255953c2ee86820409ad9fe37d91ce3fa8"
		spec["imageName"], status["image"] = image, image
		spec["postgresql"] = map[string]any{"shared_preload_libraries": []any{"age"}}
		const prefix = "data.devantler.tech/cnpg-hybrid-"
		secret.Annotations = map[string]string{
			prefix + "publication":       "v1",
			prefix + "source-generation": "3",
			prefix + "access":            "read-only",
			prefix + "user":              "reader",
			prefix + "database":          "catalog",
			prefix + "capability":        "jsonb/v1",
			prefix + "schema":            "public",
			prefix + "table":             "documents",
			prefix + "column":            "payload",
		}
		if engine.Type == "graph" {
			secret.Annotations[prefix+"capability"] = "age/1.7.0"
			secret.Annotations[prefix+"graph"] = "lineage"
		}
	default:
		t.Fatal("unknown source fixture")
	}
	source.ResourceRef = data.ProvisionedResourceReference{
		APIVersion: resource.GetAPIVersion(),
		Kind:       resource.GetKind(),
		Name:       resource.GetName(),
	}
	source.ConnectionSecretRef.Name = secret.Name
	secret.OwnerReferences = []metav1.OwnerReference{
		{
			APIVersion: resource.GetAPIVersion(),
			Kind:       resource.GetKind(),
			Name:       resource.GetName(),
			UID:        resource.GetUID(),
		},
	}
	return p, resource, secret
}
