//go:build browser

package browser_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

// TestCatalogKeyboardReturn follows a real keyboard through duplicate titles and a long list.
func TestCatalogKeyboardReturn(t *testing.T) {
	fixture, _, _ := discoveryFixture(t)
	products := make([]any, 16)
	for i := range products {
		product := discoveryProduct(fmt.Sprintf("station-%d", i))
		product["displayName"] = "harbour"
		products[i] = product
	}
	products[15] = discoveryProduct("harbour")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/products" {
			fixture.Config.Handler.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).
			Encode(map[string]any{"apiVersion": "data-product-discovery/v1", "products": products, "rejected": 0, "continue": ""})
	}))
	t.Cleanup(server.Close)
	browser := contractBrowser(t)
	for _, test := range []struct {
		theme string
		width int
	}{{"Light", 1280}, {"Dark", 320}} {
		t.Run(test.theme, func(t *testing.T) {
			page := browser.MustPage().Timeout(20 * time.Second)
			defer page.MustClose()
			page.MustSetViewport(test.width, 700, 1, false).MustNavigate(server.URL).MustWaitLoad()
			const target = `.product-card[data-key="products/harbour"]`
			page.MustElement(target).MustWaitVisible()
			page.MustElement("#appearance").MustSelect(test.theme)
			page.MustElement("#product-search").MustFocus().MustInput("public")
			page.Keyboard.MustType(input.Tab)
			page.MustElement("#owner-filter").MustInput("Harbour")
			page.Keyboard.MustType(input.Tab, input.KeyO, input.Tab, input.Tab, input.Tab)
			for range 15 {
				page.Keyboard.MustType(input.Tab)
			}
			if !page.MustEval(`()=>document.activeElement.dataset.key==="products/harbour" && scrollY>0`).
				Bool() {
				t.Fatal("keyboard did not reach the last matching product")
			}
			origin := page.MustEval(`()=>scrollY`).Int()
			for selector, want := range map[string]string{
				"#product-search": "Search products", "#owner-filter": "Owner", "#kind-filter": "Output kind",
				"#readiness-filter": "Readiness", target: "products/harbour",
			} {
				assertCatalogName(t, page, selector, want)
			}
			page.Keyboard.MustType(input.Enter)
			page.MustWait(`()=>document.activeElement.id==="interaction-title"`)
			if !page.MustEval(`()=> {
                const rect=document.activeElement.getBoundingClientRect();
                return rect.top>=0 && rect.bottom<innerHeight && document.documentElement.scrollWidth<=innerWidth;
            }`).Bool() {
				t.Error("focused details are off screen")
			}
			if !page.MustHas("#back-to-products") {
				t.Fatal("no keyboard return action")
			}
			assertCatalogName(t, page, ".copy-api", "Copy API URL for observations")
			assertCatalogName(t, page, "#back-to-products", "Back to products")
			page.Keyboard.MustType(input.Tab)
			if page.MustEval(`()=>document.activeElement.id`).Str() != "back-to-products" {
				t.Fatal("back action does not follow the focused heading")
			}
			page.Keyboard.MustType(input.Enter)
			page.MustWait(`()=>document.activeElement.dataset.key==="products/harbour"`)
			checkPosition := func() {
				t.Helper()
				if !page.MustEval(`top=>Math.abs(scrollY-top)<2 && !location.search &&
                    document.querySelector("#product-search").value==="public" &&
                    document.querySelector("#owner-filter").value==="Harbour" &&
                    document.querySelector("#kind-filter").value==="OpenAPI" &&
                    !document.querySelector('.product-card[aria-pressed="true"]')`, origin).Bool() {
					t.Fatal("lost the original search, filter, scroll or selection state")
				}
			}
			checkPosition()
			page.Keyboard.MustType(input.Enter)
			page.MustWait(`()=>document.activeElement.id==="interaction-title"`)
			page.MustEval(`()=>history.back()`)
			page.MustWait(`()=>document.activeElement.dataset.key==="products/harbour"`)
			checkPosition()
		})
	}
}

// assertCatalogName reads Chromium's computed accessible name, including native labels.
func assertCatalogName(t *testing.T, page *rod.Page, selector, want string) {
	t.Helper()
	id := page.MustElement(selector).MustDescribe().BackendNodeID
	tree, err := (proto.AccessibilityGetPartialAXTree{BackendNodeID: id}).Call(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range tree.Nodes {
		if node.BackendDOMNodeID == id && !node.Ignored && node.Name != nil &&
			strings.Contains(node.Name.Value.Str(), want) {
			return
		}
	}
	t.Errorf("%s has no accessible name containing %q", selector, want)
}
