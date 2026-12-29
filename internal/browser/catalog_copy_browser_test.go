//go:build browser

package browser_test

import (
	"testing"
	"time"

	"github.com/go-rod/rod/lib/input"
)

// TestCatalogCopyAPIOnly exercises explicit keyboard copying and the permission-denied path.
func TestCatalogCopyAPIOnly(t *testing.T) {
	server, _, _ := discoveryFixture(t)
	page := contractBrowser(
		t,
	).MustPage().
		Timeout(15 * time.Second).
		MustNavigate(server.URL).
		MustWaitLoad()
	page.MustEval(`() => {
        Object.defineProperty(navigator, "clipboard", {value: {
            writeText: async url => { window.copiedURL = url }
        }});
    }`)
	page.MustElement(".product-card").MustFocus().MustType(input.Enter)
	page.MustElement("#product-metadata").MustWaitVisible()
	if !page.MustHas(".copy-api") {
		t.Fatal("no way to copy an API URL")
	}
	const url = "https://example.test/query"
	if !page.MustEval(`() => !window.copiedURL &&
        document.querySelector("#readiness-detail").innerText.includes("Current generation has not been observed.") &&
        [...document.querySelectorAll("#product-interfaces a, .copy-api")].every(el =>
            el.getAttribute("aria-label")?.includes("observations"))`).Bool() {
		t.Fatal(
			"selection copied data or failed to identify the readiness cause and output actions",
		)
	}
	page.MustElement(".copy-api").MustFocus().MustType(input.Enter)
	page.MustElement("#copy-status").MustWait(`()=>this.textContent.includes("copied")`)
	if got := page.MustEval(`()=>window.copiedURL`).Str(); got != url {
		t.Fatalf("copied %q, want %q", got, url)
	}
	page.MustEval(
		`()=>{ navigator.clipboard.writeText = async () => { throw new Error("denied") }; }`,
	)
	page.MustElement(".copy-api").MustFocus().MustType(input.Enter)
	page.MustElement("#copy-status").MustWait(`()=>this.textContent.includes("manually")`)
	if got := page.MustEval(`()=>{const field=document.activeElement; return field.value.slice(field.selectionStart,field.selectionEnd)}`).
		Str(); got != url {
		t.Fatalf("selected %q for manual copy, want %q", got, url)
	}
	page.MustEval(`()=>history.back()`)
	page.MustElement("#product-metadata").MustWaitInvisible()
	if page.MustHas(".copy-api") ||
		page.MustEval(`()=>document.querySelector("#copy-status").textContent`).Str() != "" {
		t.Fatal("navigation retained a copy action or result")
	}
}
