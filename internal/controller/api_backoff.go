package controller

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

// The manager's single worker owns this state. Leave waiting products in
// the work queue so new events coalesce and memory stays bounded by keys.
type apiBackoff struct {
	reader   client.Reader
	delay    time.Duration
	next     time.Time
	finished time.Time
}

// Wait once per attempt, including work triggered by a new watch event.
// Always try a real reconciliation after the wait, even if a direct GET
// remains forbidden. A successful write can also establish recovery.
func (b *apiBackoff) waitForAPI(ctx context.Context) bool {
	if b == nil || b.next.IsZero() {
		return true
	}
	if d := time.Until(b.next); d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
		}
	}
	if b.delay == 0 {
		// Spread a backlog over at most 200 starts per second. Return to normal
		// scheduling as soon as the worker has been idle for a second.
		if time.Since(b.finished) >= time.Second {
			b.next = time.Time{}
		} else {
			b.next = time.Now().Add(5 * time.Millisecond)
		}
	}
	return ctx.Err() == nil
}

// Slow work is still work. Only time between reconciliations is idle.
func (b *apiBackoff) finishAPIWork() {
	if b != nil && !b.next.IsZero() {
		b.finished = time.Now()
	}
}

func (b *apiBackoff) resumeAPI() {
	if b != nil && b.delay != 0 {
		b.delay = 0
		b.finished = time.Now()
		b.next = b.finished.Add(5 * time.Millisecond)
	}
}

// An error on one source, a conflict or a denied status write does not prove
// an outage. Confirm with a bounded uncached read of this exact DataProduct.
// A cache hit alone cannot tell us whether the API has recovered.
func (b *apiBackoff) apiRetry(ctx context.Context, key client.ObjectKey, err error) time.Duration {
	if b == nil || ctx.Err() != nil || err == nil && b.delay == 0 {
		return 0
	}
	if err != nil && !apiUnavailable(err) {
		return 0
	}
	probe := readProduct(ctx, b.reader, key, &data.DataProduct{})
	if !apiUnavailable(probe) {
		b.resumeAPI()
		return 0
	}
	if ctx.Err() != nil {
		return 0
	}
	if b.delay == 0 {
		log.FromContext(ctx).
			Info("Cannot reconcile or read data products from Kubernetes. Check API availability and controller access. Retrying with backoff.")
		b.delay = 250 * time.Millisecond
	} else {
		b.delay = min(2*b.delay, 5*time.Second)
	}
	b.next = time.Now().Add(b.delay)
	if err == nil {
		return 0
	}
	return b.delay
}

func apiUnavailable(err error) bool {
	var transport net.Error
	return apierrors.IsForbidden(err) ||
		apierrors.IsUnauthorized(err) ||
		apierrors.IsServiceUnavailable(err) ||
		apierrors.IsTooManyRequests(err) ||
		apierrors.IsTimeout(err) ||
		apierrors.IsServerTimeout(err) ||
		apierrors.IsInternalError(err) ||
		errors.As(err, &transport) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.EOF)
}
