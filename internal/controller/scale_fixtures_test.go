//go:build scale

package controller

import (
	"context"
	"fmt"
	"testing"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// TestScaleFixtures pins the mix and the impact of losing the one shared SQL
// source. Exercise two groups so duplicate names and accidental sharing surface.
func TestScaleFixtures(t *testing.T) {
	t.Parallel()
	products, external := scaleFixtures(t, 20)
	r, store := scaleReconciler(t, products, external)
	check := func(warehouseReady bool) {
		t.Helper()
		for i, p := range products {
			req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)}
			got := reconcileDependencyFixture(t, r, r.Client, req)
			want := metav1.ConditionTrue
			if !warehouseReady && (i%10 == 0 || i%10 == 7 || i%10 == 9) {
				want = metav1.ConditionFalse
			}
			if ready := readyCondition(t, got); ready.Status != want {
				t.Fatalf(
					"%s Ready=%s (%s: %s), want %s",
					p.Name,
					ready.Status,
					ready.Reason,
					ready.Message,
					want,
				)
			}
		}
	}
	check(true)
	if err := store.Delete(t.Context(), external[0]); err != nil {
		t.Fatal(err)
	}
	check(false)
	external[0].SetResourceVersion("")
	if err := store.Create(t.Context(), external[0]); err != nil {
		t.Fatal(err)
	}
	check(true)
}

// scaleFixtures returns producers before their consumers. Each group of ten
// shares one SQL producer with two consumers. Only the SQL resource and its
// publication are shared across groups. No publication contains credentials.
func scaleFixtures(t *testing.T, count int) ([]*data.DataProduct, []client.Object) {
	t.Helper()
	profiles := []string{
		"sql",
		"graph",
		"document",
		"hybrid-document",
		"hybrid-graph",
		"crossplane",
	}
	products := make([]*data.DataProduct, count)
	external := make([]client.Object, 0, count+2)
	for i := range products {
		p := testProduct(fmt.Sprintf("product-%06d", i))
		p.TypeMeta = metav1.TypeMeta{APIVersion: data.GroupVersion.String(), Kind: "DataProduct"}
		p.UID = types.UID(p.Name)
		slot := i % 10
		p.Spec.Outputs[0] = scaleOutput(slot, p.Name)
		switch {
		case slot == 0 && i != 0:
			p.Spec.Source = products[0].Spec.Source.DeepCopy()
		case slot < len(profiles):
			resource, publication := scaleSource(t, p, profiles[slot])
			external = append(external, resource, publication)
		case slot == 6 || slot == 7:
			external = append(external, scaleDeployment(t, p, slot == 7))
		}
		if slot == 7 || slot == 9 {
			producer := products[i-slot]
			composeInput(t, p, producer.Name, producer.Spec.Version)
		}
		products[i] = p
	}
	return products, external
}

// Keep SQL and its consumers on the same contract family.
func scaleOutput(slot int, name string) data.OutputPort {
	protocol, endpoint, contract := data.ProtocolOpenAPI, "/query", "/openapi.json"
	switch slot {
	case 1:
		protocol, endpoint, contract = data.ProtocolGraphQL, "/graphql", "/schema.graphql"
	case 2:
		protocol, endpoint, contract = data.ProtocolAsyncAPI, "/events", "/asyncapi.json"
	case 3:
		protocol, endpoint, contract = data.ProtocolArrowFlight, "/flight", "/flight.proto"
	case 8:
		protocol, endpoint, contract = data.ProtocolDCAT, "/catalog", "/catalog.jsonld"
	}
	host := "https://" + name + ".example.test"
	return data.OutputPort{
		Name: "query", Protocol: protocol, URL: host + endpoint, ContractURL: host + contract,
	}
}

func scaleSource(
	t *testing.T,
	p *data.DataProduct,
	profile string,
) (*unstructured.Unstructured, *corev1.Secret) {
	t.Helper()
	fixture, resource, secret := diagnosticSource(t, profile)
	source := fixture.Spec.Source
	p.Spec.Source = source
	if profile != "sql" {
		name := profile + "-" + p.Name
		resource.SetName(name)
		resource.SetUID(types.UID(name))
		secret.Name = name + "-reader"
		source.ResourceRef.Name = name
		source.ConnectionSecretRef.Name = secret.Name
		secret.OwnerReferences[0].Name = name
		secret.OwnerReferences[0].UID = resource.GetUID()
	}
	secret.UID = types.UID(secret.Name)
	set := func(object map[string]any, value string, path ...string) {
		t.Helper()
		if err := unstructured.SetNestedField(object, value, path...); err != nil {
			t.Fatal(err)
		}
	}
	switch profile {
	case "crossplane":
		set(resource.Object, secret.Name, "spec", "writeConnectionSecretToRef", "name")
	case "document":
		users, found, err := unstructured.NestedSlice(resource.Object, "spec", "users")
		if err != nil || !found || len(users) != 1 {
			t.Fatal("expected one document reader")
		}
		reader, ok := users[0].(map[string]any)
		if !ok {
			t.Fatal("missing document reader")
		}
		set(reader, secret.Name, "passwordSecretRef", "name")
		if err := unstructured.SetNestedSlice(resource.Object, users, "spec", "users"); err != nil {
			t.Fatal(err)
		}
	case "hybrid-document", "hybrid-graph":
		for _, field := range []string{"currentPrimary", "targetPrimary"} {
			set(resource.Object, resource.GetName()+"-1", "status", field)
		}
	}
	return resource, secret
}

func scaleDeployment(t *testing.T, p *data.DataProduct, contract bool) *appsv1.Deployment {
	t.Helper()
	var deployment *appsv1.Deployment
	if contract {
		probe, d := contractFixture(t)
		deployment = d
		deployment.Name = "probe-" + p.Name
		p.Spec.ContractChecks = probe.Spec.ContractChecks
		p.Spec.ContractChecks[0].ResourceRef.Name = deployment.Name
		d.Spec.Template.Spec.Containers[0].Env[0].Value = p.Spec.Outputs[0].ContractURL
	} else {
		connector, d := connectorFixture(t)
		deployment = d
		deployment.Name = "connector-" + p.Name
		p.Spec.Connector = connector.Spec.Connector
		p.Spec.Connector.ResourceRef.Name = deployment.Name
		d.Spec.Template.Spec.Containers = []corev1.Container{{Name: "connector"}}
	}
	deployment.UID = types.UID(deployment.Name)
	deployment.TypeMeta = metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"}
	deployment.Spec.Selector = &metav1.LabelSelector{
		MatchLabels: map[string]string{"app": deployment.Name},
	}
	deployment.Spec.Template.Labels = map[string]string{"app": deployment.Name}
	container := &deployment.Spec.Template.Spec.Containers[0]
	container.Image = "example.test/" + container.Name + ":v1"
	return deployment
}

// scaleReconciler separates the product status store from direct metadata
// reads. Both clients use the same namespaced Crossplane resource mapping.
func scaleReconciler(
	t *testing.T,
	products []*data.DataProduct,
	external []client.Object,
) (*DataProductReconciler, client.Client) {
	t.Helper()
	objects := make([]client.Object, len(products))
	for i, p := range products {
		objects[i] = p.DeepCopy()
	}
	r, _ := provisionedReconciler(t, objects...)
	if err := appsv1.AddToScheme(r.Scheme); err != nil {
		t.Fatal(err)
	}
	store := fake.NewClientBuilder().WithScheme(r.Scheme).WithRESTMapper(r.RESTMapper()).
		WithStatusSubresource(&appsv1.Deployment{}).WithObjects(external...).Build()
	r.SourceReader = store
	r.ConnectorReader = store
	enabled := func(context.Context) bool { return true }
	r.ConnectorsEnabled = enabled
	r.ContractsEnabled = enabled
	r.EngineProvidersEnabled = enabled
	r.CompositionEnabled = enabled
	return r, store
}
