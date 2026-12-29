//go:build browser

package browser_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/input"
)

// TestCatalogSearch checks cross-page filters, cancellation and continued results against the wire contract.
func TestCatalogSearch(t *testing.T) {
	assets := emptyCatalogAssets(t)
	var searches atomic.Int32
	started, canceled := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		query := r.URL.Query()
		name, next := "local", "native"
		switch r.URL.Path {
		case "/api/v1/workspace-config":
			_, _ = w.Write([]byte(`{"discoveryEnabled":true}`))
			return
		case "/api/v2/products":
			w.Header().Set("X-Khoist-Search", "v1")
		case "/api/v2/search":
			if searches.Add(1) == 1 && query.Get("q") == "slow" {
				close(started)
				select {
				case <-r.Context().Done():
					close(canceled)
				case <-t.Context().Done():
				}
				return
			}
			if query.Get("q") != "tide" || query.Get("kind") != "GraphQL" ||
				query.Get("owner") != "Sea & Co" ||
				query.Get("readiness") != "unready" ||
				query.Has("limit") {
				t.Errorf("wrong search %s", r.URL)
				http.Error(w, "bad search", http.StatusBadRequest)
				return
			}
			name, next = "distant", "matches"
			if query.Get("continue") == "matches" {
				name, next = "last", ""
			}
		default:
			assets.ServeHTTP(w, r)
			return
		}
		product := discoveryProduct(name)
		if name != "local" {
			product["description"] = "Height of the tide"
			product["owner"] = map[string]any{"name": "Sea & Co"}
			product["outputs"] = []any{
				map[string]any{
					"name":        "forecast",
					"protocol":    "GraphQL",
					"url":         "https://example.test/tide",
					"contractUrl": "https://example.test/schema",
				},
			}
		}
		_ = json.NewEncoder(w).
			Encode(map[string]any{"apiVersion": "data-product-discovery/v1", "products": []any{product}, "rejected": 0, "continue": next})
	}))
	t.Cleanup(server.Close)
	page := contractBrowser(
		t,
	).MustPage().
		Timeout(15 * time.Second).
		MustNavigate(server.URL).
		MustWaitLoad()
	const first = `.product-card[data-key="products/local"]`
	page.MustElement(first).MustWaitVisible()
	if !page.MustHas("#owner-filter") || !page.MustHas("#kind-filter") {
		t.Fatal("cannot find a product by owner and output kind")
	}
	page.MustElement("#product-search").MustInput("slow")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("keyword search did not reach the registry")
	}
	page.MustEval(`() => {
		for (const [id, value] of Object.entries({
			"product-search":"tide","owner-filter":"Sea & Co","kind-filter":"GraphQL","readiness-filter":"unready"
		})) {
			const field = document.getElementById(id);
			field.value = value;
			field.dispatchEvent(new Event(field.tagName === "SELECT" ? "change" : "input"));
		}
	}`)
	page.MustElement(`.product-card[data-key="products/distant"]`).MustWaitVisible()
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("obsolete search still running")
	}
	page.MustEval(`() => { window.matchCard = document.querySelector(".product-card") }`)
	page.MustElement("#load-more").MustFocus().MustType(input.Enter)
	page.MustElement(`.product-card[data-key="products/last"]`).MustWaitVisible()
	if searches.Load() != 3 || len(page.MustElements(".product-card")) != 2 {
		t.Fatal("unexpected search fan-out or continued result count")
	}
	if !page.MustEval(`() => window.matchCard === document.querySelector(".product-card")`).Bool() {
		t.Fatal("continuation replaced a previously mounted card")
	}
	page.MustElement("#clear-filters").MustFocus().MustType(input.Enter)
	page.MustElement(first).MustWaitVisible()
	if searches.Load() != 3 ||
		page.MustEval(`()=>document.activeElement.id`).Str() != "product-search" {
		t.Fatal("clear filters did not restore the unfiltered catalog and focus")
	}
}

// TestCatalogCardWindow keeps even unpaged legacy catalogs navigable with a bounded set of buttons.
func TestCatalogCardWindow(t *testing.T) {
	assets := emptyCatalogAssets(t)
	var tooLarge atomic.Bool
	products := make([]any, 49)
	for i := range products {
		products[i] = discoveryProduct(fmt.Sprintf("station-%d", i))
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/workspace-config":
			_, _ = w.Write([]byte(`{}`))
		case "/api/v1/products":
			if tooLarge.Load() {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"products": products})
		default:
			assets.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	page := contractBrowser(
		t,
	).MustPage().
		Timeout(10 * time.Second).
		MustNavigate(server.URL).
		MustWaitLoad()
	page.MustElement(".product-card").MustWaitVisible()
	if n := len(page.MustElements(".product-card")); n > 48 {
		t.Fatalf("mounted %d cards at once", n)
	}
	page.MustElement("#next-products").MustFocus().MustType(input.Enter)
	page.MustElement(`.product-card[data-key="products/station-48"]`).MustWaitVisible()
	page.MustElement("#previous-products").MustFocus().MustType(input.Enter)
	page.MustElement(`.product-card[data-key="products/station-0"]`).MustWaitVisible()
	page.MustElement("#product-search").MustInput("station-48")
	page.MustElement(`.product-card[data-key="products/station-48"]`).MustWaitVisible()
	page.MustElement("#owner-filter").MustInput("harbour")
	page.MustElement("#kind-filter").MustSelect("GraphQL")
	page.MustElement("#registry-status").
		MustWait(`()=>this.textContent.includes("No products match")`)
	page.MustElement("#kind-filter").MustSelect("OpenAPI")
	page.MustElement(`.product-card[data-key="products/station-48"]`).MustWaitVisible().MustClick()
	page.MustElement("#product-interfaces a").MustWaitVisible()
	if page.MustHas(".copy-api") {
		t.Fatal("the copy action appeared with discovery off")
	}
	tooLarge.Store(true)
	page.MustElement("#refresh-products").MustClick()
	page.MustElement("#product-count").MustWait(`()=>this.textContent==="Unavailable"`)
	if !page.MustEval(`()=>document.querySelector("#registry-status").textContent.includes("enable paged discovery")`).
		Bool() {
		t.Fatal("oversized legacy catalog did not suggest paged discovery")
	}
}
