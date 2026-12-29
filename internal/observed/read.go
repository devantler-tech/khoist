// Package observed bounds and validates Kubernetes observations shared by all adapters.
package observed

import (
	"context"
	"errors"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Err also checks the deadline itself. A reader can finish after
// the deadline but before the timer goroutine has closed the context.
func Err(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

var errIdentity = errors.New("unexpected Kubernetes object identity")

// Get stops a chain of reads as soon as its shared budget runs
// out, even when discovery or a previous GET ignored cancellation.
func Get(
	ctx context.Context,
	reader client.Reader,
	key client.ObjectKey,
	obj client.Object,
) error {
	if err := Err(ctx); err != nil {
		return err
	}
	want := obj.GetObjectKind().GroupVersionKind()
	err := reader.Get(ctx, key, obj)
	if expired := Err(ctx); expired != nil {
		return expired
	}
	if err != nil {
		return err
	}
	// Metadata clients may restore the Secret kind or leave partial metadata.
	// The full source response must preserve the exact API version and kind.
	_, source := obj.(*unstructured.Unstructured)
	if client.ObjectKeyFromObject(obj) != key ||
		(source && obj.GetObjectKind().GroupVersionKind() != want) {
		return errIdentity
	}
	return nil
}
