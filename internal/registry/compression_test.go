package registry

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// fillRegistryPage answers a list with 16 products, enough to be worth compressing.
func fillRegistryPage(t *testing.T, out client.ObjectList) {
	t.Helper()
	list := discoveryProductList(t, out)
	list.Items = make([]data.DataProduct, 16)
	for i := range list.Items {
		list.Items[i] = *registryProduct()
	}
}

// With discovery off, a client that offers gzip gets the replies it always got.
func TestRegistryStaysPlainWithoutDiscovery(t *testing.T) {
	t.Parallel()
	reader := discoveryReader{
		list: func(_ context.Context, out client.ObjectList, _ ...client.ListOption) error {
			fillRegistryPage(t, out)
			return nil
		},
	}
	handler := discoveryHandler(reader, false)
	for _, path := range []string{"/", "/api/v1/products"} {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		request.Header.Set("Accept-Encoding", "gzip")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Body.Len() < 1024 ||
			response.Header().Get("Content-Encoding") != "" || response.Header().Get("Vary") != "" {
			t.Fatalf(
				"%s: %d, %d bytes, %v",
				path,
				response.Code,
				response.Body.Len(),
				response.Header(),
			)
		}
	}
}

// Measure the bytes a client actually receives, including negotiated JSON.
func TestRegistryTransferBudget(t *testing.T) {
	t.Parallel()
	lists := 0
	reader := discoveryReader{
		list: func(_ context.Context, out client.ObjectList, opts ...client.ListOption) error {
			lists++
			if (&client.ListOptions{}).ApplyOptions(opts).Limit != 16 {
				t.Fatal("unbounded page")
			}
			fillRegistryPage(t, out)
			return nil
		},
	}
	handler := discoveryHandler(reader, true)
	for _, path := range []string{"/", "/api/v2/products?limit=16"} {
		raw := discoveryRequest(t, handler, path)
		for offer, compress := range map[string]bool{"br, GZip;q=0.8": true, "gzip": true, "gzip;q=0, *": false, "gzip;q=invalid": false, "identity": false} {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
			r.Header.Set("Accept-Encoding", offer)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != 200 || w.Header().Get("Vary") != "Accept-Encoding" ||
				(w.Header().Get("Content-Encoding") == "gzip") != compress {
				t.Fatalf("%s %q: %d %v", path, offer, w.Code, w.Header())
			}
			decoded := w.Body.Bytes()
			if compress {
				if w.Body.Len() > 4096 || w.Body.Len()*2 >= raw.Body.Len() {
					t.Fatalf("%s sent %d bytes for %d", path, w.Body.Len(), raw.Body.Len())
				}
				gz, err := gzip.NewReader(w.Body)
				if err != nil {
					t.Fatal(err)
				}
				decoded, err = io.ReadAll(gz)
				if err != nil {
					t.Fatal(err)
				}
				if err = gz.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(decoded, raw.Body.Bytes()) {
				t.Fatal("representation changed")
			}
		}
	}
	if icon := discoveryRequest(
		t,
		handler,
		"/favicon.ico",
	); icon.Code != 204 || icon.Body.Len() != 0 ||
		lists != 6 {
		t.Fatalf("icon %d bytes, %d reads", icon.Body.Len(), lists)
	}
}
