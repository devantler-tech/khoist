//go:build scale && linux

package registry

import (
	"bufio"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The reader models the native page API with an immutable fictional inventory.
// Projection, admission, handlers, the compiled page and browser are real.
type scaleInventory struct {
	products  []data.DataProduct
	positions map[string]int
}

func (s *scaleInventory) List(
	_ context.Context,
	out client.ObjectList,
	opts ...client.ListOption,
) error {
	options := (&client.ListOptions{}).ApplyOptions(opts)
	list, ok := out.(*data.DataProductList)
	if !ok || options.Limit < 1 || options.Limit > 100 {
		return fmt.Errorf("invalid inventory read")
	}
	if options.Namespace != "" && options.Namespace != "products" {
		return nil
	}
	start := 0
	if options.Continue != "" {
		var err error
		start, err = strconv.Atoi(options.Continue)
		if err != nil || start < 0 || start > len(s.products) {
			return fmt.Errorf("invalid cursor")
		}
	}
	end := min(start+int(options.Limit), len(s.products))
	list.Items = append([]data.DataProduct(nil), s.products[start:end]...)
	if end < len(s.products) {
		list.Continue = strconv.Itoa(end)
	}
	return nil
}

func (s *scaleInventory) Get(
	_ context.Context,
	key client.ObjectKey,
	obj client.Object,
	_ ...client.GetOption,
) error {
	p, ok := obj.(*data.DataProduct)
	if !ok {
		return fmt.Errorf("unexpected product type")
	}
	index, found := s.positions[key.Name]
	if key.Namespace != "products" || !found {
		return apierrors.NewNotFound(
			data.GroupVersion.WithResource("dataproducts").GroupResource(),
			key.Name,
		)
	}
	s.products[index].DeepCopyInto(p)
	return nil
}

func scaleProduct(i, n int) data.DataProduct {
	name := fmt.Sprintf("product-%04d", i+1)
	names := []string{
		"Harbour arrivals",
		"Wave height",
		"Marina moorings",
		"River depth",
		"Buoy locations",
	}
	owners := []string{
		"Port operations",
		"Weather team",
		"Marine services",
		"Water resources",
		"Navigation",
	}
	kinds := []data.OutputProtocol{
		data.ProtocolOpenAPI,
		data.ProtocolAsyncAPI,
		data.ProtocolDCAT,
		data.ProtocolGraphQL,
		data.ProtocolArrowFlight,
	}
	descriptions := []string{
		"Arrival windows and berth assignments for incoming ships.",
		"Hourly observations from coastal weather stations.",
		"Public mooring capacity by marina and season.",
		"Daily readings from the river gauge network.",
		"Survey positions for navigational markers.",
	}
	slot := i % len(names)
	title, owner, kind := fmt.Sprintf("%s %04d", names[slot], i+1), owners[slot], kinds[slot]
	if i == n-1 {
		title, owner, kind = "Estuary currents", "Tidal research", data.ProtocolGraphQL
	}
	p := data.DataProduct{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       "products",
			Name:            name,
			Generation:      1,
			ResourceVersion: "1",
		},
		Spec: data.DataProductSpec{
			ID:          "urn:example:" + name,
			Name:        title,
			Description: descriptions[slot],
			Owner:       data.ProductOwner{Name: owner},
			Version:     "v1.0.0",
			Outputs: []data.OutputPort{
				{
					Name:        "observations",
					Protocol:    kind,
					URL:         "https://harbour.example.test/" + name,
					ContractURL: "https://harbour.example.test/" + name + "/contract",
				},
			},
		},
	}
	c := metav1.Condition{
		Type:               data.ConditionReady,
		Status:             metav1.ConditionTrue,
		ObservedGeneration: 1,
		Reason:             "DependenciesReady",
		Message:            "All inputs are ready.",
	}
	if i%7 == 0 {
		p.Spec.Connector = &data.Connector{
			Adapter: "deployment/v1",
			ResourceRef: data.ConnectorResourceReference{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
				Name:       name,
			},
		}
		c.Status = metav1.ConditionFalse
		c.Reason = "ConnectorNotReady"
		c.Message = "Wait for all desired connector replicas to be updated, ready, and available."
	}
	p.Status.ObservedGeneration = 1
	p.Status.Conditions = []metav1.Condition{c}
	if i%7 == 0 {
		c.Type = data.ConditionConnectorReady
		p.Status.Conditions = append(p.Status.Conditions, c)
	}
	return p
}

// TestRegistryScale runs only when started by the local measurement script.
func TestRegistryScale(t *testing.T) {
	n, err := strconv.Atoi(os.Getenv("KHOIST_REGISTRY_SIZE"))
	if err != nil {
		t.Skip("use scripts/measure-registry.mjs")
	}
	if n != 10 && n != 100 && n != 1000 && n != 5000 {
		t.Fatal("invalid inventory size")
	}
	reader := &scaleInventory{
		positions: make(map[string]int, n),
		products:  make([]data.DataProduct, n),
	}
	for i := range reader.products {
		reader.products[i] = scaleProduct(i, n)
		reader.positions[reader.products[i].Name] = i
	}
	enabled := func(context.Context) bool { return true }
	options := HandlerOptions{DiscoveryEnabled: enabled}
	options.Search = &SearchIndex{synced: func() bool { return true }}
	for i := range reader.products {
		options.Search.store(&reader.products[i])
	}
	server := httptest.NewServer(NewHandlerWithOptions(reader, options))
	defer server.Close()
	fmt.Println(server.URL)
	_ = bufio.NewScanner(os.Stdin).Scan()
}
