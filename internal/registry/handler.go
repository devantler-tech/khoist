// Package registry exposes portable product descriptors and the reference registry UI.
package registry

import (
	"context"
	"embed"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	datav1alpha1 "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/internal/uibundle"
	"github.com/devantler-tech/khoist/web"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

//go:embed ui/*
var uiFiles embed.FS

// HandlerOptions controls registry discovery and declared input compatibility.
type HandlerOptions struct {
	Search             *SearchIndex
	DiscoveryEnabled   func(context.Context) bool
	LineageEnabled     func(context.Context) bool
	InputCompatibility func(datav1alpha1.InputPort, *datav1alpha1.DataProduct) string
}

// NewHandlerWithOptions builds the registry with independently evaluated discovery gates.
func NewHandlerWithOptions(reader client.Reader, options HandlerOptions) http.Handler {
	bundle, bundleErr := uibundle.Load(
		uiFiles,
		"ui/index.html",
		uibundle.StylesheetWithBase(uiFiles, "ui/registry.css"),
		uibundle.Source{
			FS:          uiFiles,
			Path:        "ui/registry.js",
			ContentType: "text/javascript; charset=utf-8",
		},
		uibundle.Source{
			FS:          uiFiles,
			Path:        "ui/lineage.js",
			ContentType: "text/javascript; charset=utf-8",
		},
		uibundle.Source{
			FS:          web.Assets,
			Path:        "metadata.js",
			ContentType: "text/javascript; charset=utf-8",
		},
		uibundle.Source{
			FS:          web.Assets,
			Path:        "descriptor.js",
			ContentType: "text/javascript; charset=utf-8",
		},
	)
	server := &server{
		search: options.Search,
		reader: reader, bundle: bundle, bundleErr: bundleErr,
		discoveryEnabled: options.DiscoveryEnabled,
		lineageEnabled:   options.LineageEnabled, inputCompatibility: options.InputCompatibility,
		lineageSlot: make(chan struct{}, 1),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/products", server.listProducts)
	mux.HandleFunc("GET /api/v1/workspace-config", server.workspaceConfig)
	mux.HandleFunc("GET /api/v1/", http.NotFound)
	mux.HandleFunc("GET /api/v2/products", server.discoveryProducts)
	mux.HandleFunc("GET /api/v2/search", server.searchProducts)
	mux.HandleFunc("GET /api/v2/products/{namespace}/{name}", server.discoveryProduct)
	mux.HandleFunc("GET /api/v2/products/{namespace}/{name}/lineage", server.productLineage)
	mux.HandleFunc("GET /api/v2/schema", server.discoverySchema)
	mux.HandleFunc("GET /api/v2/", http.NotFound)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /", server.registryUI)
	mux.HandleFunc("GET /assets/{asset}", server.registryAsset)

	return compressRegistry(mux, options.DiscoveryEnabled)
}

// workspaceConfig advertises metadata capabilities, never product presentation grants.
func (s *server) workspaceConfig(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(writer).Encode(struct {
		DiscoveryEnabled bool `json:"discoveryEnabled"`
		LineageEnabled   bool `json:"lineageEnabled"`
	}{
		DiscoveryEnabled: s.discoveryEnabled != nil && s.discoveryEnabled(request.Context()),
		LineageEnabled:   s.lineageAvailable(request.Context()),
	})
}

// registryUI serves the current workspace document.
func (s *server) registryUI(writer http.ResponseWriter, request *http.Request) {
	if s.bundleErr != nil {
		http.Error(writer, "Unable to load the registry UI.", http.StatusInternalServerError)

		return
	}

	setUISecurityHeaders(writer)
	s.bundle.ServeHTML(writer)
}

// registryAsset resolves only an exact compiled asset name.
func (s *server) registryAsset(writer http.ResponseWriter, request *http.Request) {
	if s.bundleErr != nil {
		http.Error(writer, "Unable to load the registry UI.", http.StatusInternalServerError)
		return
	}
	setUISecurityHeaders(writer)
	s.bundle.ServeAsset(writer, request, request.PathValue("asset"))
}

// setUISecurityHeaders denies publisher frames and confines workspace connections to its own origin.
func setUISecurityHeaders(writer http.ResponseWriter) {
	writer.Header().Set(
		"Content-Security-Policy",
		"default-src 'self'; connect-src 'self'; frame-src 'none'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'",
	)
	writer.Header().Set("Permissions-Policy", "camera=(), geolocation=(), microphone=()")
	writer.Header().Set("Referrer-Policy", "no-referrer")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
}

type server struct {
	search             *SearchIndex
	bundle             *uibundle.Bundle
	bundleErr          error
	reader             client.Reader
	discoveryEnabled   func(context.Context) bool
	lineageEnabled     func(context.Context) bool
	inputCompatibility func(datav1alpha1.InputPort, *datav1alpha1.DataProduct) string
	lineageSlot        chan struct{}
}

type productCollection struct {
	Products []productDescriptor `json:"products"`
}

type productDescriptor struct {
	Namespace        string                    `json:"namespace"`
	Name             string                    `json:"name"`
	ID               string                    `json:"id"`
	DisplayName      string                    `json:"displayName"`
	Description      string                    `json:"description"`
	Version          string                    `json:"version"`
	Owner            datav1alpha1.ProductOwner `json:"owner"`
	DocumentationURL string                    `json:"documentationUrl,omitempty"`
	Inputs           []datav1alpha1.InputPort  `json:"inputs,omitempty"`
	Outputs          []datav1alpha1.OutputPort `json:"outputs"`
	// UI is read only when validating saved version 1 descriptors.
	UI          *LegacyDescriptorUI        `json:"ui,omitempty"`
	Ready       bool                       `json:"ready"`
	Readiness   readinessDescriptor        `json:"readiness"`
	Composition *readinessDescriptor       `json:"composition,omitempty"`
	Lineage     []datav1alpha1.InputStatus `json:"lineage,omitempty"`
}

type readinessDescriptor struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// readProducts lists products within five seconds and discards a page that arrives after the deadline.
func (s *server) readProducts(
	ctx context.Context,
	options ...client.ListOption,
) (*datav1alpha1.DataProductList, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	products := &datav1alpha1.DataProductList{}
	if err := s.reader.List(ctx, products, options...); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return products, nil
}

// listProducts publishes a complete bounded inventory or rejects an incomplete read.
func (s *server) listProducts(writer http.ResponseWriter, request *http.Request) {
	products, err := s.readProducts(request.Context(), client.Limit(100))
	if err != nil {
		http.Error(writer, "Unable to read data products.", http.StatusInternalServerError)
		return
	}
	if len(products.Items) > 100 || products.Continue != "" {
		discoveryFailure(
			writer,
			http.StatusRequestEntityTooLarge,
			"collection-too-large",
			"The legacy inventory is too large. Use paged discovery when enabled.",
		)
		return
	}

	sort.Slice(products.Items, func(left, right int) bool {
		leftKey := products.Items[left].Namespace + "/" + products.Items[left].Name
		rightKey := products.Items[right].Namespace + "/" + products.Items[right].Name

		return leftKey < rightKey
	})

	descriptors := make([]productDescriptor, 0, len(products.Items))
	for index := range products.Items {
		descriptors = append(descriptors, descriptorFor(&products.Items[index]))
	}

	data, err := json.Marshal(productCollection{Products: descriptors})
	if err != nil || len(data) > maxDiscoveryResponseBytes {
		discoveryFailure(
			writer,
			http.StatusRequestEntityTooLarge,
			"collection-too-large",
			"The legacy inventory exceeds the response bound.",
		)
		return
	}
	writeDiscoveryJSON(writer, data)
}

// descriptorFor projects published metadata while withholding readiness and lineage from stale generations.
func descriptorFor(product *datav1alpha1.DataProduct) productDescriptor {
	condition := meta.FindStatusCondition(product.Status.Conditions, datav1alpha1.ConditionReady)
	readiness := readinessDescriptor{
		Reason:  "Unknown",
		Message: "The controller has not reported readiness yet.",
	}
	ready := false
	if !product.DeletionTimestamp.IsZero() {
		readiness.Reason = "ProductDeleting"
		readiness.Message = "The product is being deleted."
	} else if condition != nil {
		if condition.ObservedGeneration != product.Generation {
			readiness.Reason = "StatusStale"
			readiness.Message = "The controller has not reconciled the current product generation."
		} else {
			readiness.Reason = condition.Reason
			readiness.Message = condition.Message
			ready = condition.Status == "True"
		}
	}

	var composition *readinessDescriptor
	var lineage []datav1alpha1.InputStatus
	if observed := meta.FindStatusCondition(
		product.Status.Conditions,
		datav1alpha1.ConditionCompositionReady,
	); observed != nil {
		composition = &readinessDescriptor{
			Reason:  "StatusStale",
			Message: "Composition has not been observed for the current product generation.",
		}
		if observed.ObservedGeneration == product.Generation {
			composition.Reason, composition.Message = observed.Reason, observed.Message
			lineage = product.Status.Inputs
		}
	}
	return productDescriptor{
		Namespace:        product.Namespace,
		Name:             product.Name,
		ID:               product.Spec.ID,
		DisplayName:      product.Spec.Name,
		Description:      product.Spec.Description,
		Version:          product.Spec.Version,
		Owner:            product.Spec.Owner,
		DocumentationURL: product.Spec.DocumentationURL,
		Inputs:           product.Spec.Inputs,
		Outputs:          product.Spec.Outputs,
		Ready:            ready,
		Readiness:        readiness,
		Composition:      composition,
		Lineage:          lineage,
	}
}
