//go:build scale && linux

package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TestScaleAPI exercises optimistic status writes and watch delivery through
// the same client-go transport as the controller.
func TestScaleAPI(t *testing.T) {
	t.Parallel()
	products, external := scaleFixtures(t, 10)
	api := newScaleAPI(t, products, external)
	r, _ := provisionedReconciler(t)
	c, err := client.NewWithWatch(
		&rest.Config{Host: api.URL},
		client.Options{Mapper: r.RESTMapper(), Scheme: r.Scheme},
	)
	if err != nil {
		t.Fatal(err)
	}
	list := &data.DataProductList{}
	if err := c.List(t.Context(), list); err != nil || len(list.Items) != 10 {
		t.Fatalf("list: %v, %d products", err, len(list.Items))
	}
	events, err := c.Watch(
		t.Context(),
		&data.DataProductList{},
		&client.ListOptions{Raw: &metav1.ListOptions{ResourceVersion: list.ResourceVersion}},
	)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Stop()
	p := &list.Items[0]
	stale := p.DeepCopy()
	p.Status.ObservedGeneration = p.Generation
	if err := c.Status().Update(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := c.Status().Update(t.Context(), stale); !apierrors.IsConflict(err) {
		t.Fatalf("expected status conflict, got %v", err)
	}
	api.mu.Lock()
	api.change(p.Name)
	api.remove(p.Name)
	api.mu.Unlock()
	for _, want := range []watch.EventType{watch.Modified, watch.Modified, watch.Deleted} {
		select {
		case event := <-events.ResultChan():
			if event.Type != want {
				t.Fatalf("watch event %s, expected %s", event.Type, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", want)
		}
	}
}

type scaleCounts struct {
	Get, List, Watch, Put, Rejected, Unchanged int
}

type scaleAPI struct {
	URL       string
	t         *testing.T
	external  map[string]json.RawMessage
	mu        sync.Mutex
	products  map[string]*data.DataProduct
	counts    scaleCounts
	missing   string
	misses    int
	refuse    bool
	version   int
	watchers  map[chan scaleEvent]struct{}
	onRequest func(string)
}

type scaleEvent struct {
	Type   watch.EventType   `json:"type"`
	Object *data.DataProduct `json:"object"`
}

// Only the operations used by the manager are served. External resources
// are immutable. There is no full Secret representation on this server.
func newScaleAPI(t *testing.T, products []*data.DataProduct, external []client.Object) *scaleAPI {
	t.Helper()
	api := &scaleAPI{
		t:        t,
		products: make(map[string]*data.DataProduct, len(products)),
		external: make(map[string]json.RawMessage, len(external)),
		watchers: make(map[chan scaleEvent]struct{}),
	}
	for _, p := range products {
		api.publish(watch.Added, p.DeepCopy())
	}
	for _, object := range external {
		gvk := object.GetObjectKind().GroupVersionKind()
		resource, _ := meta.UnsafeGuessKindToResource(gvk)
		route := "/apis/" + gvk.GroupVersion().
			String() +
			"/namespaces/products/" + resource.Resource + "/" + object.GetName()
		if secret, ok := object.(*corev1.Secret); ok {
			route = "/api/v1/namespaces/products/secrets/" + secret.Name
			object = &metav1.PartialObjectMetadata{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "meta.k8s.io/v1",
					Kind:       "PartialObjectMetadata",
				},
				ObjectMeta: secret.ObjectMeta,
			}
		}
		payload, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		api.external[route] = payload
	}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	t.Cleanup(server.CloseClientConnections)
	api.URL = server.URL
	return api
}

// publish installs an immutable snapshot. The caller holds mu throughout a
// mutation so watch order exactly matches resource versions.
func (api *scaleAPI) publish(kind watch.EventType, p *data.DataProduct) {
	api.version++
	p.ResourceVersion = strconv.Itoa(api.version)
	if kind == watch.Deleted {
		delete(api.products, p.Name)
	} else {
		api.products[p.Name] = p
	}
	for events := range api.watchers {
		select {
		case events <- scaleEvent{Type: kind, Object: p}:
		default:
			api.t.Error("loopback API watch backlog exceeded")
		}
	}
}

func (api *scaleAPI) change(name string) {
	p := api.products[name].DeepCopy()
	p.Generation++
	p.Spec.Description += " Revised."
	api.publish(watch.Modified, p)
}

func (api *scaleAPI) remove(name string) {
	api.publish(watch.Deleted, api.products[name].DeepCopy())
}

const (
	scaleProductRoute = "/apis/data.devantler.tech/v1alpha1/namespaces/products/dataproducts"
	scaleProductList  = "/apis/data.devantler.tech/v1alpha1/dataproducts"
)

func (api *scaleAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	route := r.URL.Path
	list := route == scaleProductList || route == scaleProductRoute
	stream := list && r.URL.Query().Get("watch") == "true"
	put := r.Method == http.MethodPut
	var updated data.DataProduct
	if put {
		if err := json.NewDecoder(r.Body).Decode(&updated); err != nil {
			api.t.Errorf("status body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	api.mu.Lock()
	switch {
	case stream:
		api.counts.Watch++
	case list:
		api.counts.List++
	case put:
		api.counts.Put++
	default:
		api.counts.Get++
	}
	if api.refuse {
		api.counts.Rejected++
		api.mu.Unlock()
		api.status(w, http.StatusForbidden, metav1.StatusReasonForbidden)
		return
	}
	if api.onRequest != nil {
		api.onRequest(route)
	}
	if stream {
		api.watch(w, r)
		return
	}
	code, reason, value := api.response(r, &updated)
	api.mu.Unlock()
	if code != http.StatusOK {
		api.status(w, code, reason)
		return
	}
	if err := json.NewEncoder(w).Encode(value); err != nil && r.Context().Err() == nil {
		api.t.Errorf("loopback response: %v", err)
	}
}

func (api *scaleAPI) status(w http.ResponseWriter, code int32, reason metav1.StatusReason) {
	w.WriteHeader(int(code))
	_ = json.NewEncoder(w).Encode(&metav1.Status{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
		Status:   metav1.StatusFailure,
		Reason:   reason,
		Code:     code,
		Message:  http.StatusText(int(code)),
	})
}

func (api *scaleAPI) response(
	r *http.Request,
	updated *data.DataProduct,
) (int32, metav1.StatusReason, any) {
	route := r.URL.Path
	if r.Method == http.MethodGet {
		if route == scaleProductList || route == scaleProductRoute {
			return http.StatusOK, "", api.snapshot()
		}
		if body, ok := api.external[route]; ok {
			if api.missing == path.Base(route) {
				api.misses++
				return http.StatusNotFound, metav1.StatusReasonNotFound, nil
			}
			if strings.Contains(route, "/secrets/") &&
				!strings.Contains(r.Header.Get("Accept"), "as=PartialObjectMetadata") {
				api.t.Error("unexpected full Secret read")
				return http.StatusNotAcceptable, metav1.StatusReasonNotAcceptable, nil
			}
			return http.StatusOK, "", body
		}
		if path.Dir(route) == scaleProductRoute {
			if p := api.products[path.Base(route)]; p != nil {
				return http.StatusOK, "", p
			}
			return http.StatusNotFound, metav1.StatusReasonNotFound, nil
		}
	}
	if r.Method == http.MethodPut && route == scaleProductRoute+"/"+updated.Name+"/status" {
		current := api.products[updated.Name]
		if current == nil {
			return http.StatusNotFound, metav1.StatusReasonNotFound, nil
		}
		if updated.ResourceVersion != current.ResourceVersion || updated.UID != current.UID {
			return http.StatusConflict, metav1.StatusReasonConflict, nil
		}
		if reflect.DeepEqual(current.Status, updated.Status) {
			api.counts.Unchanged++
			return http.StatusOK, "", current
		}
		next := current.DeepCopy()
		next.Status = updated.Status
		api.publish(watch.Modified, next)
		return http.StatusOK, "", next
	}
	api.t.Errorf("unexpected loopback request %s %s", r.Method, route)
	return http.StatusNotFound, metav1.StatusReasonNotFound, nil
}

func (api *scaleAPI) snapshot() *data.DataProductList {
	list := &data.DataProductList{
		TypeMeta: metav1.TypeMeta{APIVersion: data.GroupVersion.String(), Kind: "DataProductList"},
		ListMeta: metav1.ListMeta{ResourceVersion: strconv.Itoa(api.version)},
		Items:    make([]data.DataProduct, 0, len(api.products)),
	}
	for _, p := range api.products {
		list.Items = append(list.Items, *p)
	}
	slices.SortFunc(
		list.Items,
		func(a, b data.DataProduct) int { return strings.Compare(a.Name, b.Name) },
	)
	return list
}

// watch takes over the caller's lock. Register before streaming the initial
// snapshot, so no status change can slip between the snapshot and the stream.
func (api *scaleAPI) watch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var initial *data.DataProductList
	if query.Get("sendInitialEvents") == "true" {
		initial = api.snapshot()
	} else if rv := query.Get("resourceVersion"); rv != "" && rv != "0" && rv != strconv.Itoa(api.version) {
		api.mu.Unlock()
		api.status(w, http.StatusGone, metav1.StatusReasonExpired)
		return
	}
	events := make(chan scaleEvent, 2*len(api.products)+256)
	api.watchers[events] = struct{}{}
	api.mu.Unlock()
	defer func() {
		api.mu.Lock()
		delete(api.watchers, events)
		api.mu.Unlock()
	}()
	stream := http.NewResponseController(w)
	encoder := json.NewEncoder(w)
	if initial != nil {
		for i := range initial.Items {
			if err := encoder.Encode(
				scaleEvent{Type: watch.Added, Object: &initial.Items[i]},
			); err != nil {
				return
			}
		}
		marker := &data.DataProduct{
			TypeMeta: metav1.TypeMeta{APIVersion: data.GroupVersion.String(), Kind: "DataProduct"},
			ObjectMeta: metav1.ObjectMeta{
				ResourceVersion: initial.ResourceVersion,
				Annotations:     map[string]string{metav1.InitialEventsAnnotationKey: "true"},
			},
		}
		if err := encoder.Encode(scaleEvent{Type: watch.Bookmark, Object: marker}); err != nil {
			return
		}
	}
	for stream.Flush() == nil {
		select {
		case <-r.Context().Done():
			return
		case event := <-events:
			if err := encoder.Encode(event); err != nil {
				return
			}
		}
	}
}
