// Package catalogtest reads the published catalog in tests of its consumers.
package catalogtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	datav1 "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/internal/catalog"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// Get requests the enabled catalog named id from the real handler over an inventory of products.
func Get(t *testing.T, id string, products ...client.Object) *httptest.ResponseRecorder {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := datav1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(products...).Build()
	handler, err := catalog.NewHandler(
		reader,
		catalog.Options{ID: id, Enabled: func(context.Context) bool { return true }},
	)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(
		response,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/catalog", nil),
	)
	return response
}
