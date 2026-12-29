package registry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/cache"
	runtimeCache "sigs.k8s.io/controller-runtime/pkg/cache"
)

// SearchIndex holds only validated public projections from the controller's
// existing watch. The exact lookup and snapshot list still use the API reader.
type SearchIndex struct {
	mu      sync.Mutex
	synced  func() bool
	entries map[string]searchEntry
	keys    []string
}

type searchEntry struct {
	body        json.RawMessage
	text, owner string
	kinds       []data.OutputProtocol
	ready       bool
}

// WatchSearch registers before the manager starts. The listener must catch up
// with the initial list before it can answer a query.
func WatchSearch(ctx context.Context, c runtimeCache.Cache) (*SearchIndex, error) {
	informer, err := c.GetInformer(ctx, &data.DataProduct{}, runtimeCache.BlockUntilSynced(false))
	if err != nil {
		return nil, fmt.Errorf("watch search inventory: %w", err)
	}
	index := &SearchIndex{}
	handle, err := informer.AddEventHandler(index.handler())
	if err != nil {
		return nil, fmt.Errorf("track search inventory: %w", err)
	}
	index.synced = handle.HasSynced
	return index, nil
}

func (s *SearchIndex) handler() cache.ResourceEventHandlerFuncs {
	return cache.ResourceEventHandlerFuncs{
		AddFunc:    s.store,
		UpdateFunc: func(_, current any) { s.store(current) },
		DeleteFunc: func(old any) {
			key, err := cache.DeletionHandlingMetaNamespaceKeyFunc(old)
			if err != nil {
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.entries, key)
			s.keys = nil
		},
	}
}

// Encode once per observation. Never retain the Kubernetes object, credential
// references or arbitrary status text. Invalid rows have no searchable fields.
func (s *SearchIndex) store(obj any) {
	p, ok := obj.(*data.DataProduct)
	if !ok {
		return
	}
	key := p.Namespace + "/" + p.Name
	row := searchEntry{}
	d := portableDescriptorFor(p)
	if body, err := encodeDescriptor(d); err == nil {
		row.body = body
		row.ready = d.Ready
		row.owner = strings.ToLower(d.Owner.Name)
		row.text = strings.ToLower(strings.Join([]string{
			d.DisplayName, d.Description, d.Owner.Name, d.Namespace, d.Name, key, d.ID,
		}, " "))
		for _, out := range d.Outputs {
			if !slices.Contains(row.kinds, out.Protocol) {
				row.kinds = append(row.kinds, out.Protocol)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]searchEntry)
	}
	if _, existing := s.entries[key]; !existing {
		s.keys = nil
	}
	s.entries[key] = row
}

type searchQuery struct {
	prefix, after, namespace, term, owner, readiness string
	kind                                             data.OutputProtocol
}

// Bind an exclusive key to the filters without making a replica-local session.
func parseSearch(raw string) (searchQuery, bool) {
	var q searchQuery
	if len(raw) > maxCursorBytes+8192 {
		return q, false
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return q, false
	}
	for name, items := range values {
		if len(items) != 1 || !utf8.ValidString(items[0]) {
			return q, false
		}
		switch name {
		case "continue", "namespace", "readiness", "kind":
		case "q", "owner":
			if len(items[0]) > 1024 {
				return q, false
			}
		default:
			return q, false
		}
	}
	q.namespace = values.Get("namespace")
	q.kind = data.OutputProtocol(values.Get("kind"))
	q.readiness = values.Get("readiness")
	if (q.namespace != "" && len(validation.IsDNS1123Label(q.namespace)) != 0) ||
		(q.kind != "" && !validPublicProtocol(q.kind)) ||
		!slices.Contains([]string{"", "all", "ready", "unready"}, q.readiness) {
		return q, false
	}
	q.term = strings.ToLower(strings.TrimSpace(values.Get("q")))
	q.owner = strings.ToLower(strings.TrimSpace(values.Get("owner")))
	cursor := values.Get("continue")
	values.Del("continue")
	q.prefix = values.Encode() + "\n"
	if cursor == "" {
		return q, true
	}
	if len(cursor) > maxCursorBytes {
		return q, false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	after, ok := strings.CutPrefix(string(decoded), q.prefix)
	ns, name, _ := strings.Cut(after, "/")
	if err != nil || !ok || strings.ContainsAny(cursor, "\r\n") ||
		len(validation.IsDNS1123Label(ns)) != 0 ||
		len(validation.IsDNS1123Subdomain(name)) != 0 ||
		(q.namespace != "" && ns != q.namespace) {
		return q, false
	}
	q.after = after
	return q, true
}

func (q searchQuery) matches(row searchEntry) bool {
	return strings.Contains(row.text, q.term) && strings.Contains(row.owner, q.owner) &&
		(q.kind == "" || slices.Contains(row.kinds, q.kind)) &&
		(q.readiness != "ready" || row.ready) && (q.readiness != "unready" || !row.ready)
}

// Walk sorted keys, never all Kubernetes objects. Bound both the response and
// the number of keys inspected on very large or sparsely matching inventories.
func (s *SearchIndex) page(ctx context.Context, q searchQuery) discoveryPage {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keys == nil {
		s.keys = slices.Sorted(maps.Keys(s.entries))
	}
	page := discoveryPage{APIVersion: discoveryVersion, Products: make([]json.RawMessage, 0, 16)}
	prefix := ""
	if q.namespace != "" {
		prefix = q.namespace + "/"
	}
	start, found := slices.BinarySearch(s.keys, max(prefix, q.after))
	if found {
		start++
	}
	var last string
	for i, key := range s.keys[start:] {
		if !strings.HasPrefix(key, prefix) || ctx.Err() != nil {
			break
		}
		row := s.entries[key]
		match := row.body == nil || q.matches(row)
		if i >= 5000 || (match && len(page.Products)+page.Rejected >= 16) {
			page.Continue = base64.RawURLEncoding.EncodeToString([]byte(q.prefix + last))
			break
		}
		last = key
		if row.body == nil {
			page.Rejected++
		} else if match {
			page.Products = append(page.Products, row.body)
		}
	}
	return page
}

func (s *server) searchProducts(w http.ResponseWriter, r *http.Request) {
	if !s.discoveryAllowed(w, r) {
		return
	}
	if s.search == nil {
		http.NotFound(w, r)
		return
	}
	q, ok := parseSearch(r.URL.RawQuery)
	if !ok {
		discoveryFailure(
			w,
			http.StatusBadRequest,
			"invalid-query",
			"Use a word, owner, output protocol, readiness, namespace and the unchanged continuation.",
		)
		return
	}
	if s.search.synced == nil || !s.search.synced() {
		discoveryFailure(
			w,
			http.StatusServiceUnavailable,
			"search-starting",
			"The inventory is loading. Try again shortly.",
		)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	body, err := json.Marshal(s.search.page(ctx, q))
	if err != nil || ctx.Err() != nil || len(body) > maxDiscoveryResponseBytes {
		discoveryFailure(
			w,
			http.StatusServiceUnavailable,
			"search-unavailable",
			"Narrow your search and try again.",
		)
		return
	}
	writeDiscoveryJSON(w, body)
}
