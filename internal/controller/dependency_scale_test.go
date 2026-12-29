package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	connector "github.com/devantler-tech/khoist/internal/connector/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// Two paths through a diamond converge on a consumer that closes a cycle.
// The original watch already queues the changed product.
func TestDependencyIndexSelection(t *testing.T) {
	t.Parallel()
	a, b, c, d := testProduct("a"), testProduct("b"), testProduct("c"), testProduct("d")
	composeInput(t, a, b.Name, "v1.0.0")
	composeInput(t, a, c.Name, "v1.0.0")
	composeInput(t, b, d.Name, "v1.0.0")
	composeInput(t, c, d.Name, "v1.0.0")
	composeInput(t, d, a.Name, "v1.0.0")
	duplicate := b.Spec.Inputs[0]
	duplicate.Name = "extra"
	duplicate.ProductRef.Namespace = d.Namespace
	b.Spec.Inputs = append(b.Spec.Inputs, duplicate)
	other := testProduct("other")
	other.Namespace = "private"
	other.Spec.Inputs = []data.InputPort{duplicate}
	if len(indexProductInputs(other)) != 0 ||
		!slices.Equal(indexProductInputs(b), []string{"products/d"}) {
		t.Fatal("indexed a cross-namespace or duplicate edge")
	}
	for _, mode := range []string{"direct", "graph", "missing branch"} {
		graph := mode != "direct"
		r := compositionReconciler(t, a, b, c, d, other)
		r.CompositionEnabled = func(context.Context) bool { return graph }
		reads := map[string]int{}
		interceptCompositionReads(t, r, interceptor.Funcs{
			List: func(ctx context.Context, store client.WithWatch, out client.ObjectList, options ...client.ListOption) error {
				opts := (&client.ListOptions{}).ApplyOptions(options)
				if opts.Namespace != d.Namespace || opts.FieldSelector == nil {
					t.Fatal("unscoped dependency lookup")
				}
				key, ok := opts.FieldSelector.RequiresExactMatch(producerIndexField)
				if !ok || reads[key] != 0 {
					t.Fatalf("broad or repeated producer lookup: %q", key)
				}
				reads[key]++
				if mode == "missing branch" && key == "products/b" {
					// The other side of the diamond can still reach a.
					return errors.New("list unavailable")
				}
				return store.List(ctx, out, options...)
			},
		})
		var got []string
		for _, req := range r.requestsForDependency(t.Context(), d) {
			got = append(got, req.String())
		}
		want := []string{"products/b", "products/c"}
		lookups := 1
		if graph {
			want = []string{"products/a", "products/b", "products/c"}
			lookups = 4
		}
		if !slices.Equal(got, want) || len(reads) != lookups {
			t.Fatalf("%s requests=%v reads=%v", mode, got, reads)
		}
	}
}

type failedProducerIndex struct {
	ctrl.Manager
	err error
}

func (m failedProducerIndex) GetFieldIndexer() client.FieldIndexer { return m }

func (m failedProducerIndex) IndexField(
	context.Context,
	client.Object,
	string,
	client.IndexerFunc,
) error {
	return m.err
}

func TestProducerIndexRegistrationFailure(t *testing.T) {
	t.Parallel()
	m := failedProducerIndex{err: errors.New("index unavailable")}
	r := &DataProductReconciler{}
	if err := r.SetupWithManager(m); !errors.Is(err, m.err) {
		t.Fatalf("controller started without the required field index: %v", err)
	}
}

// TestDependencyRequestBudget keeps the work per product bounded as the number
// of unrelated pairs grows. Count API requests separately from cache lookups:
// a single cached List can still return every product for every event.
func TestDependencyRequestBudget(t *testing.T) {
	t.Parallel()
	for _, graph := range []bool{false, true} {
		for _, size := range []int{10, 100, 1000} {
			got := measureDependencyRequests(t, size, graph)
			t.Logf(
				"products=%d composition=%t cache_get=%d cache_list=%d listed_rows=%d deployment_get=%d status_update=%d",
				size,
				graph,
				got.gets,
				got.lists,
				got.rows,
				got.deployments,
				got.writes,
			)
			// Two passes need one named Deployment GET each, but only the
			// initial pass should publish status. Each pair has one edge.
			lists := size
			if graph {
				lists += size / 2 // Also look up the consumers of each leaf.
			}
			if got.deployments != 2*size || got.writes != size ||
				got.gets > 3*size || got.lists > lists || got.rows > size/2 {
				t.Errorf(
					"products=%d composition=%t exceeded request or cache work budget",
					size,
					graph,
				)
			}
		}
	}
}

type dependencyRequests struct {
	gets, lists, rows   int
	deployments, writes int
}

func measureDependencyRequests(t *testing.T, size int, graph bool) dependencyRequests {
	t.Helper()
	product, deployment := connectorFixture(t)
	var count dependencyRequests
	objects := make([]client.Object, 0, size)
	// Use a client-go index rather than emulating a field selector by
	// scanning all products on every lookup.
	index := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{
		producerIndexField: func(obj any) ([]string, error) {
			p, ok := obj.(*data.DataProduct)
			if !ok {
				t.Fatalf("unexpected object %T", obj)
			}
			return indexProductInputs(p), nil
		},
	})
	responses := map[string][]byte{}
	for i := range size {
		p := product.DeepCopy()
		if i%4 >= 2 {
			p.Namespace = "other"
		}
		p.Name = fmt.Sprintf("product-%d", i/4*2+i%2)
		p.Spec.ID = "urn:example:" + p.Namespace + ":" + p.Name
		if i%2 == 1 {
			ref := data.ProductReference{Name: objects[i-1].GetName(), Output: "query"}
			if p.Namespace == "other" {
				ref.Namespace = p.Namespace
			}
			p.Spec.Inputs = []data.InputPort{{Name: "input", ProductRef: ref}}
		}
		objects = append(objects, p)
		if err := index.Add(p); err != nil {
			t.Fatal(err)
		}
		if i == 0 || i == 2 {
			deployment.Namespace = p.Namespace
			deployment.TypeMeta = metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"}
			payload, err := json.Marshal(deployment)
			if err != nil {
				t.Fatal(err)
			}
			responses["/apis/apps/v1/namespaces/"+p.Namespace+"/deployments/export"] = payload
		}
	}
	r, store := connectorReconciler(t)
	r.CompositionEnabled = func(context.Context) bool { return graph }
	r.Client = interceptor.NewClient(store, interceptor.Funcs{
		Get: func(_ context.Context, _ client.WithWatch, key client.ObjectKey, o client.Object, _ ...client.GetOption) error {
			count.gets++
			value, found, err := index.GetByKey(key.String())
			p, srcOK := value.(*data.DataProduct)
			dst, dstOK := o.(*data.DataProduct)
			if !found || err != nil || !srcOK || !dstOK {
				t.Fatalf("unexpected get %s %T: %v", key, o, err)
			}
			p.DeepCopyInto(dst)
			return nil
		},
		List: func(_ context.Context, _ client.WithWatch, out client.ObjectList, options ...client.ListOption) error {
			count.lists++
			list, ok := out.(*data.DataProductList)
			if !ok {
				t.Fatalf("unexpected list %T", out)
			}
			opts := (&client.ListOptions{}).ApplyOptions(options)
			var items []any
			if opts.FieldSelector != nil {
				key, ok := opts.FieldSelector.RequiresExactMatch(producerIndexField)
				if !ok || key == "" {
					t.Fatal("expected an exact producer index lookup")
				}
				var err error
				items, err = index.ByIndex(producerIndexField, key)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				items = index.List()
			}
			list.Items = make([]data.DataProduct, len(items))
			for i, item := range items {
				p, ok := item.(*data.DataProduct)
				if !ok || opts.Namespace != "" && p.Namespace != opts.Namespace {
					t.Fatal("index returned a product in the wrong namespace")
				}
				list.Items[i] = *p
			}
			count.rows += len(list.Items)
			return nil
		},
		SubResourceUpdate: func(_ context.Context, _ client.Client, name string, obj client.Object, _ ...client.SubResourceUpdateOption) error {
			if name != "status" {
				t.Fatalf("unexpected update to %s", name)
			}
			count.writes++
			return index.Update(obj.DeepCopyObject())
		},
	})
	// Count real client-go requests without a server or a rate limiter.
	reader, err := connector.NewDeploymentReader(&rest.Config{
		Host: "https://api.example.invalid", QPS: -1,
		Transport: dependencyTransport{responses: responses, count: &count},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.ConnectorReader = reader
	for i, obj := range objects {
		requests := r.requestsForDependency(t.Context(), obj)
		if i%2 == 1 {
			if len(requests) != 0 {
				t.Fatalf("leaf %s had consumers", obj.GetName())
			}
		} else if len(requests) != 1 || requests[0].NamespacedName != client.ObjectKeyFromObject(objects[i+1]) {
			t.Fatalf("incorrect consumers of %v: %v", client.ObjectKeyFromObject(obj), requests)
		}
	}
	for range 2 {
		for _, obj := range objects {
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(obj)}
			if _, err := r.Reconcile(t.Context(), req); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, obj := range index.List() {
		p, ok := obj.(*data.DataProduct)
		if !ok {
			t.Fatalf("unexpected stored object %T", obj)
		}
		if ready := readyCondition(t, p); ready.Status != metav1.ConditionTrue {
			t.Fatalf("product %s did not become ready: %s", p.Name, ready.Reason)
		}
	}
	return count
}

type dependencyTransport struct {
	responses map[string][]byte
	count     *dependencyRequests
}

func (tr dependencyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.count.deployments++
	payload, ok := tr.responses[req.URL.Path]
	if req.Method != http.MethodGet || !ok {
		return nil, fmt.Errorf("unexpected Kubernetes request %s %s", req.Method, req.URL.Path)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(payload)),
	}, nil
}
