package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	"github.com/devantler-tech/khoist/internal/config"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

// Use virtual time so the count budget is independent of CPU speed.
func TestSharedAPIBackoff(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const count = 1000
		denied := apierrors.NewForbidden(
			schema.GroupResource{Group: data.GroupVersion.Group, Resource: "dataproducts"},
			"test",
			errors.New("private-address"),
		)
		var lines bytes.Buffer
		ctx := log.IntoContext(t.Context(), zap.New(zap.WriteTo(&lines)))
		r, store := testProductReconciler(t)
		blocked := true
		var writes, probes int
		r.Client = interceptor.NewClient(store, interceptor.Funcs{
			Get: func(_ context.Context, _ client.WithWatch, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
				p, ok := obj.(*data.DataProduct)
				if !ok {
					t.Fatalf("unexpected object %T", obj)
				}
				testProduct(key.Name).DeepCopyInto(p)
				return nil
			},
			SubResourceUpdate: func(_ context.Context, _ client.Client, sub string, _ client.Object, _ ...client.SubResourceUpdateOption) error {
				if sub != "status" {
					t.Fatal("unexpected write")
				}
				writes++
				if blocked {
					return denied
				}
				return nil
			},
		})
		reader := interceptor.NewClient(store, interceptor.Funcs{
			Get: func(ctx context.Context, _ client.WithWatch, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
				probes++
				if blocked {
					return denied
				}
				return r.Get(ctx, key, obj)
			},
		})
		r.backoff = &apiBackoff{reader: reader}
		key := func(i int) ctrl.Request {
			return ctrl.Request{
				NamespacedName: client.ObjectKey{
					Namespace: "products",
					Name:      fmt.Sprintf("product-%d", i),
				},
			}
		}
		start := time.Now()
		for i := 0; time.Since(start) < 10*time.Minute; i++ {
			result, err := r.Reconcile(ctx, key(i%count))
			if err != nil || result.RequeueAfter <= 0 {
				t.Fatalf("worker would log this error or forget the retry: %v, %v", result, err)
			}
			if writes > 130 || probes > 130 {
				t.Fatal("outage work grew with the number of products")
			}
		}
		if writes == 0 || probes == 0 || strings.Contains(lines.String(), "private-address") ||
			!strings.Contains(lines.String(), "Check API availability and controller access") ||
			bytes.Count(lines.Bytes(), []byte("\n")) != 1 {
			t.Fatalf("writes=%d probes=%d logs=%q", writes, probes, lines.String())
		}
		blocked = false
		base := writes
		slots := map[time.Duration]int{}
		for i := range count {
			result, err := r.Reconcile(ctx, key(i))
			if err != nil || !result.IsZero() {
				t.Fatalf("failed to resume: %v, %v", result, err)
			}
			slot := time.Since(start) / (100 * time.Millisecond)
			slots[slot]++
			if slots[slot] > 20 {
				t.Fatalf("recovery burst: %d writes", slots[slot])
			}
		}
		if writes-base != count {
			t.Fatal("skipped products during recovery")
		}
	})
}

// A denied status write with a readable product is a scoped permission error.
// Even if both operations fail for one product, the next product must make
// progress and clear the delay after its first successful publication.
func TestAPIPermissionScope(t *testing.T) {
	t.Parallel()
	for _, both := range []bool{false, true} {
		t.Run(fmt.Sprintf("read-denied-%t", both), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				denied := apierrors.NewForbidden(
					schema.GroupResource{Group: data.GroupVersion.Group, Resource: "dataproducts"},
					"private",
					errors.New("private-address"),
				)
				blocked, healthy := testProduct("blocked"), testProduct("healthy")
				r, store := testProductReconciler(t, blocked, healthy)
				blockedKey := client.ObjectKeyFromObject(blocked)
				r.Client = interceptor.NewClient(store, interceptor.Funcs{
					SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
						if obj.GetName() == blocked.Name {
							return denied
						}
						return c.SubResource(sub).Update(ctx, obj, opts...)
					},
				})
				probes := 0
				direct := interceptor.NewClient(store, interceptor.Funcs{
					Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						probes++
						if key != blockedKey {
							t.Fatalf("unexpected probe %v", key)
						}
						if both {
							return denied
						}
						return c.Get(ctx, key, obj, opts...)
					},
				})
				r.backoff = &apiBackoff{reader: direct}
				result, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: blockedKey})
				if both {
					if err != nil || result.RequeueAfter <= 0 {
						t.Fatal("expected a delayed retry")
					}
				} else if !apierrors.IsForbidden(err) || !result.IsZero() || r.backoff.delay != 0 {
					t.Fatalf("lost scoped permission failure: %v, %v", result, err)
				}
				req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(healthy)}
				got := reconcileDependencyFixture(t, r, store, req)
				requireReadyCondition(t, got, "True", "DependenciesReady")
				if probes != 1 || r.backoff.delay != 0 {
					t.Fatal("unrelated product did not clear the delay")
				}
			})
		})
	}
}

func TestAPIBackoffRecovery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := testProduct("warehouse")
		r, store := testProductReconciler(t, p)
		key := client.ObjectKeyFromObject(p)
		outage := apierrors.NewServiceUnavailable("test")
		b := &apiBackoff{reader: interceptor.NewClient(store, interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return outage
			},
		})}
		ctx := t.Context()
		if got := b.apiRetry(
			ctx,
			key,
			apierrors.NewConflict(schema.GroupResource{}, p.Name, outage),
		); got != 0 {
			t.Fatal("conflict caused a shared delay")
		}
		for _, delay := range []time.Duration{
			250 * time.Millisecond, 500 * time.Millisecond, time.Second,
			2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second,
		} {
			if !b.waitForAPI(ctx) || b.apiRetry(ctx, key, outage) != delay {
				t.Fatalf("expected backoff %v", delay)
			}
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if b.waitForAPI(cancelled) {
			t.Fatal("shutdown ignored during outage")
		}
		b.reader = r.Client
		if !b.waitForAPI(ctx) || b.apiRetry(ctx, key, nil) != 0 || b.delay != 0 {
			t.Fatal("successful read did not end the outage")
		}
		time.Sleep(2 * time.Second)
		if !b.waitForAPI(ctx) || !b.next.IsZero() {
			t.Fatal("idle worker kept pacing")
		}
	})
}

// A slow in-flight read is still work. It must not be mistaken for an idle
// queue and release the rest of the backlog at once.
func TestRecoveryPaceAfterSlowRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := testProduct("slow")
		r, store := testProductReconciler(t, p)
		r.backoff = &apiBackoff{reader: store, delay: time.Second}
		r.backoff.resumeAPI()
		calls := map[time.Time]int{}
		r.Client = interceptor.NewClient(store, interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				now := time.Now()
				calls[now]++
				if calls[now] > 1 {
					t.Fatal("backlog released in a burst after one slow read")
				}
				if len(calls) == 1 {
					time.Sleep(1500 * time.Millisecond)
				}
				return c.Get(ctx, key, obj, opts...)
			},
		})
		for range 3 {
			if _, err := r.Reconcile(
				t.Context(),
				ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)},
			); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// readyManager gives setup a reader and stops it at the index, before any watch starts.
type readyManager struct {
	failedProducerIndex
	reader client.Reader
}

func (m readyManager) GetAPIReader() client.Reader { return m.reader }

func TestAPIBackoffGate(t *testing.T) {
	t.Parallel()
	if _, err := config.APIBackoffEnabled("invalid"); err == nil {
		t.Fatal("invalid switch accepted")
	}
	denied := apierrors.NewUnauthorized("private-address")
	for _, value := range []string{"", "false", "true"} {
		on, err := config.APIBackoffEnabled(value)
		if err != nil || on != (value == "true") {
			t.Fatalf("%q: enabled=%t err=%v", value, on, err)
		}
		p := testProduct("product")
		r, store := testProductReconciler(t, p)
		api := interceptor.NewClient(store, interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return denied
			},
		})
		r.Client = api
		r.APIBackoffEnabled = func(context.Context) bool { return on }
		stop := errors.New("index unavailable")
		setup := readyManager{failedProducerIndex: failedProducerIndex{err: stop}, reader: api}
		if err := r.SetupWithManager(setup); !errors.Is(err, stop) {
			t.Fatal(err)
		}
		// Off, the queue retries each product by itself. On, the worker owns the delay.
		result, err := r.Reconcile(
			t.Context(),
			ctrl.Request{NamespacedName: client.ObjectKeyFromObject(p)},
		)
		if (err == nil) != on || (result.RequeueAfter > 0) != on {
			t.Fatalf("%q: result=%v err=%v", value, result, err)
		}
	}
}
