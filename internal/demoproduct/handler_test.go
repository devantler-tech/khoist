package demoproduct_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/devantler-tech/khoist/internal/demoproduct"
)

// TestRetiredPresentationRoutes keeps the public API and independent release consumer usable.
func TestRetiredPresentationRoutes(t *testing.T) {
	t.Parallel()
	handler := demoproduct.NewHandler()
	for _, path := range []string{"/ui", "/assets/product.js", "/assets/product.css", "/ui-contract-config", "/ksail-releases/ui-contract-config"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(
			response,
			httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil),
		)
		if response.Code != http.StatusNotFound {
			t.Errorf("retired route %s: status=%d want=404", path, response.Code)
		}
	}
	for _, path := range []string{"/api/observations", "/openapi.json", "/healthz", "/ksail-releases/ui", "/ksail-releases/openapi.json", "/ksail-releases/assets/product.js"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(
			response,
			httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil),
		)
		if response.Code != http.StatusOK {
			t.Errorf("retained route %s: status=%d want=200", path, response.Code)
		}
		if strings.Contains(response.Body.String(), "postMessage") ||
			strings.Contains(response.Body.String(), "ui-contract-config") ||
			strings.Contains(response.Body.String(), "data-product-ui/") {
			t.Errorf("retained route %s publishes the retired presentation runtime", path)
		}
	}
}

func TestHandlerPublishesPortableContract(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		path        string
		contentType string
		contains    string
	}{
		{
			name:        "OpenAPI contract",
			path:        "/openapi.json",
			contentType: "application/json",
			contains:    `"title":"Harbour observations"`,
		},
	}

	handler := demoproduct.NewHandler()
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodGet,
				testCase.path,
				nil,
			)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			if response.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want %d", testCase.path, response.Code, http.StatusOK)
			}
			if got := response.Header().Get("Content-Type"); got != testCase.contentType {
				t.Errorf("Content-Type = %q, want %q", got, testCase.contentType)
			}
			if !strings.Contains(response.Body.String(), testCase.contains) {
				t.Errorf("GET %s body does not contain %q", testCase.path, testCase.contains)
			}
		})
	}
}

func TestHandlerPublishesValidOpenAPIJSON(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/openapi.json", nil)
	response := httptest.NewRecorder()
	demoproduct.NewHandler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}

	var document struct {
		OpenAPI string                     `json:"openapi"`
		Paths   map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &document); err != nil {
		t.Fatalf("decode published OpenAPI document: %v", err)
	}
	if document.OpenAPI != "3.1.0" {
		t.Errorf("OpenAPI version = %q, want 3.1.0", document.OpenAPI)
	}
	if _, exists := document.Paths["/api/observations"]; !exists {
		t.Error("published contract does not describe the observation query")
	}
}

func TestHandlerQueriesProductData(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/api/observations?station=nordhavn",
		nil,
	)
	response := httptest.NewRecorder()
	demoproduct.NewHandler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}

	var body struct {
		Items []struct {
			Station string `json:"station"`
		} `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Station != "nordhavn" {
		t.Fatalf("items = %#v, want only nordhavn", body.Items)
	}
}

func TestHandlerAllowsSandboxedProductUIToReadPublicData(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/observations", nil)
	request.Header.Set("Origin", "null")
	response := httptest.NewRecorder()
	demoproduct.NewHandler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
	if got := response.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("Access-Control-Allow-Credentials = %q, want no credential sharing", got)
	}
}

func TestHandlerRejectsUnsupportedMethods(t *testing.T) {
	t.Parallel()

	handler := demoproduct.NewHandler()
	for _, path := range []string{
		"/api/observations", "/openapi.json", "/healthz",
		"/ksail-releases/ui", "/ksail-releases/openapi.json", "/ksail-releases/assets/product.js",
	} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			for _, step := range []struct {
				method string
				status int
			}{{http.MethodPost, 405}, {http.MethodGet, 200}} {
				req := httptest.NewRequestWithContext(t.Context(), step.method, path, nil)
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, req)
				if response.Code != step.status {
					t.Errorf("%s returned %d, want %d", step.method, response.Code, step.status)
				}
			}
		})
	}
}
