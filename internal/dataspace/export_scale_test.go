package dataspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/internal/catalog"
	"github.com/devantler-tech/khoist/internal/controller"
	"github.com/devantler-tech/khoist/internal/registry"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The reader returns real pages and exact named products without a live cluster.
type inventory struct {
	items []*data.DataProduct
	index map[string]*data.DataProduct
	calls int
}

func (r *inventory) List(
	_ context.Context,
	out client.ObjectList,
	opts ...client.ListOption,
) error {
	r.calls++
	list, ok := out.(*data.DataProductList)
	options := (&client.ListOptions{}).ApplyOptions(opts)
	start := 0
	var err error
	if options.Continue != "" {
		start, err = strconv.Atoi(options.Continue)
	}
	if !ok || err != nil || start < 0 || start >= len(r.items) || options.Limit < 1 ||
		options.Limit > int64(min(16, 257-start)) {
		return errors.New("invalid catalog page")
	}
	end := min(start+int(options.Limit), len(r.items))
	for _, item := range r.items[start:end] {
		list.Items = append(list.Items, *item.DeepCopy())
	}
	if end < len(r.items) {
		list.Continue = strconv.Itoa(end)
	}
	return nil
}

func (r *inventory) Get(
	_ context.Context,
	key client.ObjectKey,
	out client.Object,
	_ ...client.GetOption,
) error {
	r.calls++
	p, ok := out.(*data.DataProduct)
	if !ok || r.index[key.String()] == nil {
		return errors.New("unknown trace node")
	}
	r.index[key.String()].DeepCopyInto(p)
	return nil
}

// Four-way trees stay inside the depth budget even when all 1,000 products
// are reachable. Give each root two outputs to exercise their ordering.
func productTree(start, size int, reverse bool) *inventory {
	r := &inventory{index: map[string]*data.DataProduct{}}
	for i := range size {
		name := fmt.Sprintf("product-%04d", start+i)
		p := &data.DataProduct{
			ObjectMeta: metav1.ObjectMeta{
				Name: name, Namespace: "products", Generation: 1,
				Annotations: map[string]string{"data.devantler.tech/dcat-type": "Dataset"},
			},
			Spec: data.DataProductSpec{
				ID:          "urn:example:" + name,
				Name:        name,
				Description: "Harbour readings",
				Version:     "v1.0.0",
				Owner:       data.ProductOwner{Name: "Marine team"},
			},
		}
		for _, port := range []string{"query", "summary"} {
			base := "https://data.example/" + name + "/" + port
			p.Spec.Outputs = append(
				p.Spec.Outputs,
				data.OutputPort{
					Name:        port,
					Protocol:    data.ProtocolOpenAPI,
					URL:         base,
					ContractURL: base + "/contract",
				},
			)
			if i != 0 {
				break
			}
		}
		if i != 0 {
			parent := r.items[(i-1)/4]
			parent.Spec.Inputs = append(parent.Spec.Inputs, data.InputPort{
				Name:       name,
				ProductRef: data.ProductReference{Name: name, Output: "query"},
			})
		}
		r.items = append(r.items, p)
		r.index["products/"+name] = p
	}
	if reverse {
		slices.Reverse(r.items)
		for _, p := range r.items {
			slices.Reverse(p.Spec.Outputs)
			slices.Reverse(p.Spec.Inputs)
		}
	}
	return r
}

type exportSample struct {
	body          []byte
	err           error
	status, calls int
}

type exportCall func() exportSample

func httpExport(tb testing.TB, kind string, start, size int, reverse bool) exportCall {
	tb.Helper()
	r := productTree(start, size, reverse)
	enabled := func(context.Context) bool { return true }
	var handler http.Handler
	var path string
	if kind == "DCAT" {
		var err error
		handler, err = catalog.NewHandler(
			r,
			catalog.Options{ID: fmt.Sprintf("urn:example:catalog-%d", start), Enabled: enabled},
		)
		if err != nil {
			tb.Fatal(err)
		}
		path = "/api/v1/catalog"
	} else {
		handler = registry.NewHandlerWithOptions(r, registry.HandlerOptions{
			DiscoveryEnabled:   enabled,
			LineageEnabled:     enabled,
			InputCompatibility: controller.DeclaredInputCompatibility,
		})
		path = fmt.Sprintf("/api/v2/products/products/product-%04d/lineage", start)
	}
	return func() exportSample {
		r.calls = 0
		w := httptest.NewRecorder()
		handler.ServeHTTP(
			w,
			httptest.NewRequestWithContext(tb.Context(), http.MethodGet, path, nil),
		)
		return exportSample{body: w.Body.Bytes(), status: w.Code, calls: r.calls}
	}
}

// A controller cannot emit a 1,000-dataset snapshot. For the negative DSP
// case combine four independent graphs, leaving the 2 MiB byte budget intact.
func dspExport(tb testing.TB, start, size int, reverse bool) exportCall {
	tb.Helper()
	var source sourceCatalog
	for offset := start; offset < start+size; offset += 250 {
		result := httpExport(tb, "DCAT", offset, 250, false)()
		var part sourceCatalog
		if result.status != 200 || json.Unmarshal(result.body, &part) != nil {
			tb.Fatal("missing source catalog")
		}
		source.Context, source.Type, source.ID = part.Context, part.Type, part.ID
		source.Datasets = append(source.Datasets, part.Datasets...)
		source.Services = append(source.Services, part.Services...)
	}
	bindings := bindingsDocument{
		ID:          fmt.Sprintf("urn:example:dsp-%d", start),
		Participant: "urn:example:provider",
		Version:     "dsp-catalog/v1",
	}
	bindings.Service.ID = "urn:example:service"
	bindings.Service.Endpoint = "https://connector.example/dsp"
	for _, dataset := range source.Datasets {
		b := datasetBinding{ID: dataset.ID}
		for _, d := range dataset.Distributions {
			b.Distributions = append(
				b.Distributions,
				distributionBinding{
					ID:       dataset.ID + "-transfer-" + d.Title,
					SourceID: d.ID,
					Format:   "https://transfer.example/pull",
				},
			)
			b.Offers = append(
				b.Offers,
				offer{
					ID:         dataset.ID + "-offer-" + d.Title,
					Type:       "Offer",
					Assigner:   bindings.Participant,
					Permission: []rule{{Action: "use"}},
				},
			)
		}
		if reverse {
			slices.Reverse(b.Distributions)
			slices.Reverse(b.Offers)
		}
		bindings.Datasets = append(bindings.Datasets, b)
	}
	if reverse {
		slices.Reverse(bindings.Datasets)
	}
	raw, err := json.Marshal(source)
	if err != nil || len(raw) > maxCatalog {
		tb.Fatal("source fixture exceeds byte limit")
	}
	rules, err := json.Marshal(bindings)
	if err != nil || len(rules) > maxBindings {
		tb.Fatal("binding fixture exceeds byte limit")
	}
	return func() exportSample {
		body, err := Export(bytes.NewReader(raw), bytes.NewReader(rules))
		return exportSample{body: body, err: err}
	}
}

func exportBatch(tb testing.TB, kind string, size, total int, reverse bool) []exportCall {
	tb.Helper()
	var calls []exportCall
	for start := 0; start < total; start += size {
		if kind == "DSP" {
			calls = append(calls, dspExport(tb, start, size, reverse))
		} else {
			calls = append(calls, httpExport(tb, kind, start, size, reverse))
		}
	}
	return calls
}

func TestExportCountsAndOrder(t *testing.T) {
	for _, kind := range []string{"DCAT", "DSP", "lineage"} {
		for _, size := range []int{250, 1000} {
			t.Run(fmt.Sprintf("%s/%d", kind, size), func(t *testing.T) {
				forward := exportBatch(t, kind, size, size, false)
				reverse := exportBatch(t, kind, size, size, true)
				for i, call := range forward {
					got, other := call(), reverse[i]()
					if !bytes.Equal(got.body, other.body) ||
						fmt.Sprint(got.err) != fmt.Sprint(other.err) ||
						got.status != other.status ||
						got.calls != other.calls {
						t.Fatalf("order affected %s output %d", kind, i)
					}
					got.check(t, kind, size)
				}
			})
		}
	}
}

func (got exportSample) check(tb testing.TB, kind string, size int) {
	tb.Helper()
	if len(got.body) > 2<<20 {
		tb.Fatal("exceeded response budget")
	}
	if kind == "DSP" && size == 1000 {
		if got.err == nil || !strings.Contains(got.err.Error(), "256") ||
			len(got.body) != 0 {
			tb.Fatal("missing DSP dataset limit")
		}
		return
	}
	if kind == "DCAT" && size == 1000 {
		if got.status != 413 || got.calls != 17 ||
			!bytes.Contains(got.body, []byte("256-product")) ||
			bytes.Contains(got.body, []byte("dcat:dataset")) {
			tb.Fatal("missing DCAT scan limit")
		}
		return
	}
	var output struct {
		Catalog  []json.RawMessage `json:"dcat:dataset"`
		Dataset  []json.RawMessage
		Nodes    []json.RawMessage
		Edges    []json.RawMessage
		Complete bool
		Issues   []string
	}
	if got.err != nil || json.Unmarshal(got.body, &output) != nil {
		tb.Fatalf("invalid output: %v", got.err)
	}
	switch kind {
	case "DCAT":
		if got.status != 200 || got.calls != 16 || len(output.Catalog) != size {
			tb.Fatal("incomplete DCAT export")
		}
	case "DSP":
		if len(output.Dataset) != size {
			tb.Fatal("incomplete DSP export")
		}
	case "lineage":
		if got.status != 200 || got.calls != min(size, 256) ||
			len(output.Nodes) != got.calls ||
			len(output.Edges) > 1024 {
			tb.Fatalf(
				"unexpected trace counts: %d reads %d nodes %d edges",
				got.calls,
				len(output.Nodes),
				len(output.Edges),
			)
		}
		if size == 1000 &&
			(output.Complete || !slices.Equal(output.Issues, []string{"product-limit"})) {
			tb.Fatal("missing trace limit")
		}
		if size == 250 && (!output.Complete || len(output.Edges) != size-1) {
			tb.Fatal("incomplete small trace")
		}
	}
}

// Each iteration attempts one oversize export or four independent complete
// exports covering the same 1,000 products. Exclude fixture setup from timing.
func BenchmarkProductExports(b *testing.B) {
	for _, kind := range []string{"DCAT", "DSP", "lineage"} {
		for _, size := range []int{250, 1000} {
			b.Run(fmt.Sprintf("%s/%d", kind, size), func(b *testing.B) {
				batch := exportBatch(b, kind, size, 1000, false)
				results := make([]exportSample, len(batch))
				b.ReportAllocs()
				for b.Loop() {
					for i, call := range batch {
						results[i] = call()
					}
				}
				total, requests := 0, 0
				for _, result := range results {
					result.check(b, kind, size)
					total += len(result.body)
					requests += result.calls
				}
				b.ReportMetric(float64(total), "output-B")
				b.ReportMetric(float64(requests), "reads")
			})
		}
	}
}
