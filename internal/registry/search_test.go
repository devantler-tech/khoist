package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A user can reach the last result with one request and no native page scan.
// Ordinary discovery and exact reads still go to the API server.
func TestSearchInventoryBudget(t *testing.T) {
	t.Parallel()
	lists, gets := 0, 0
	reader := discoveryReader{
		list: func(_ context.Context, out client.ObjectList, _ ...client.ListOption) error {
			lists++
			discoveryProductList(t, out).Items = []data.DataProduct{*registryProduct()}
			return nil
		},
		get: func(_ context.Context, _ client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
			gets++
			registryProduct().DeepCopyInto(discoveryProductObject(t, obj))
			return nil
		},
	}
	index := &SearchIndex{synced: func() bool { return true }}
	handler := NewHandlerWithOptions(
		reader,
		HandlerOptions{DiscoveryEnabled: func(context.Context) bool { return true }, Search: index},
	)
	if w := discoveryRequest(
		t,
		handler,
		"/api/v2/products",
	); w.Header().Get("X-Khoist-Search") != "v1" ||
		w.Code != 200 {
		t.Fatal("missing search capability")
	}
	if w := discoveryRequest(
		t,
		handler,
		"/api/v2/products/products/customer-catalog",
	); w.Code != 200 {
		t.Fatal("exact lookup failed")
	}
	events := index.handler()
	for i := 1000; i > 0; i-- {
		p := registryProduct()
		p.Name = fmt.Sprintf("item-%04d", i)
		if i == 1000 {
			p.Spec.Owner.Name = "Marine research"
			p.Spec.Description = "Tidal analysis"
			p.Generation = 1
			p.Spec.Outputs[0].Protocol = data.ProtocolGraphQL
		}
		events.OnAdd(p, false)
	}
	read := func(query string, n int) discoveryPage {
		t.Helper()
		w := discoveryRequest(t, handler, "/api/v2/search?"+query)
		var page discoveryPage
		if w.Code != 200 || w.Body.Len() > 32<<10 || json.Unmarshal(w.Body.Bytes(), &page) != nil ||
			len(page.Products) != n {
			t.Fatalf(
				"search %s: %d, %d bytes, %d results",
				query,
				w.Code,
				w.Body.Len(),
				len(page.Products),
			)
		}
		return page
	}
	for _, query := range []string{"q=TIDAL", "owner=marine", "kind=GraphQL", "readiness=unready", "q=products/item-1000&namespace=products&owner=research&kind=GraphQL"} {
		page := read(query, 1)
		if page.Continue != "" || !strings.Contains(string(page.Products[0]), "item-1000") {
			t.Fatalf("missing final result for %q", query)
		}
	}
	read("namespace=other", 0)
	first := read("readiness=ready", 16)
	second := read("readiness=ready&continue="+first.Continue, 16)
	if !strings.Contains(string(first.Products[0]), "item-0001") ||
		!strings.Contains(string(second.Products[0]), "item-0017") {
		t.Fatal("unstable order or continuation")
	}
	w := discoveryRequest(t, handler, "/api/v2/search?kind=GraphQL&continue="+first.Continue)
	if w.Code != 400 {
		t.Fatal("reused a cursor with different filters")
	}
	p := registryProduct()
	p.Name = "item-1000"
	events.OnUpdate(nil, p)
	read("owner=marine", 0)
	p.Spec.Description = strings.Repeat("x", 17<<10)
	events.OnUpdate(nil, p)
	if r := read("q=item-1000", 0); r.Rejected != 1 {
		t.Fatal("lost omission count")
	}
	events.OnDelete(cache.DeletedFinalStateUnknown{Key: "products/item-1000", Obj: p})
	if r := read("q=item-1000", 0); r.Rejected != 0 {
		t.Fatal("deleted entry remains")
	}
	if lists != 1 || gets != 1 {
		t.Fatalf("got %d lists and %d reads", lists, gets)
	}
}

func TestSearchAdmission(t *testing.T) {
	t.Parallel()
	enabled, synced := false, false
	options := HandlerOptions{
		DiscoveryEnabled: func(context.Context) bool { return enabled },
		Search:           &SearchIndex{synced: func() bool { return synced }},
	}
	handler := NewHandlerWithOptions(discoveryReader{}, options)
	test := func(query string, code int) {
		t.Helper()
		w := discoveryRequest(t, handler, "/api/v2/search?"+query)
		if w.Code != code || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("query %q returned %d", query, w.Code)
		}
	}
	test("q=a", http.StatusNotFound)
	enabled = true
	test("q=a", http.StatusServiceUnavailable)
	synced = true
	for _, query := range []string{"q=%ff", "q=b&q=a", "owner=" + strings.Repeat("x", 1025), "kind=Other", "readiness=false", "limit=100", "namespace=upperCase", "continue=!"} {
		test(query, http.StatusBadRequest)
	}
	test("", http.StatusOK)
}

// Kubernetes accepts long subdomain labels that cannot be published in a
// descriptor. The exclusive key may be such an omitted row.
func TestSearchPastRejectedKey(t *testing.T) {
	t.Parallel()
	index := &SearchIndex{synced: func() bool { return true }}
	for i := range 17 {
		p := registryProduct()
		p.Name = fmt.Sprintf("a%02d", i)
		switch i {
		case 15:
			p.Name = strings.Repeat("b", 64)
		case 16:
			p.Name = "final"
		}
		index.store(p)
	}
	h := NewHandlerWithOptions(discoveryReader{}, HandlerOptions{
		DiscoveryEnabled: func(context.Context) bool { return true },
		Search:           index,
	})
	first := discoveryRequest(t, h, "/api/v2/search?q=customer")
	var page discoveryPage
	if json.Unmarshal(first.Body.Bytes(), &page) != nil || page.Rejected != 1 ||
		len(page.Products) != 15 || page.Continue == "" {
		t.Fatal("expected a full page with one omitted key")
	}
	next := discoveryRequest(t, h, "/api/v2/search?q=customer&continue="+page.Continue)
	if next.Code != 200 || json.Unmarshal(next.Body.Bytes(), &page) != nil ||
		len(
			page.Products,
		) != 1 || page.Continue != "" || !strings.Contains(string(page.Products[0]), "final") {
		t.Fatalf("lost next match: %d %s", next.Code, next.Body.String())
	}
}
