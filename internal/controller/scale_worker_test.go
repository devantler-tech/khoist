//go:build scale && linux

package controller

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"sync"
	"syscall"
	"testing"
	"time"

	data "github.com/devantler-tech/khoist/api/v1alpha1"
	connector "github.com/devantler-tech/khoist/internal/connector/v1"
	provider "github.com/devantler-tech/khoist/internal/provider/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
)

// The parent hosts the fixture server. Only the manager process contributes
// to the CPU and peak RSS samples. Each restart starts a new high-water mark.
type scaleSample struct {
	Gets, Lists, Rows, Seen, Deleted int
	CPU, RSS                         int64
	Logs                             int64
}

type scaleCache struct {
	client.Client
	mu            sync.Mutex
	calls         scaleSample
	seen, deleted map[string]bool
}

func (c *scaleCache) Get(
	ctx context.Context,
	key client.ObjectKey,
	obj client.Object,
	opts ...client.GetOption,
) error {
	err := c.Client.Get(ctx, key, obj, opts...)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls.Gets++
	c.seen[key.Name] = true
	if errors.IsNotFound(err) {
		c.deleted[key.Name] = true
	}
	return err
}

func (c *scaleCache) List(
	ctx context.Context,
	out client.ObjectList,
	opts ...client.ListOption,
) error {
	err := c.Client.List(ctx, out, opts...)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls.Lists++
	if list, ok := out.(*data.DataProductList); ok {
		c.calls.Rows += len(list.Items)
	}
	return err
}

func (c *scaleCache) sample(t *testing.T, reset bool) scaleSample {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatal(err)
	}
	s := c.calls
	s.Seen, s.Deleted = len(c.seen), len(c.deleted)
	s.CPU = (usage.Utime.Nano() + usage.Stime.Nano()) / 1000
	s.RSS = usage.Maxrss
	if reset {
		c.calls = scaleSample{}
		clear(c.seen)
		clear(c.deleted)
	}
	return s
}

const scalePoll = 5 * time.Second

// TestScaleWorker is a private subprocess of TestProductScale. Never consult
// kubeconfig, discovery, cloud credentials or an existing cluster.
func TestScaleWorker(t *testing.T) {
	host := os.Getenv("KHOIST_SCALE_LOOPBACK")
	if host == "" {
		t.Skip("started by TestProductScale")
	}
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`).MatchString(host) {
		t.Fatal("expected a local fixture server")
	}
	var lines scaleLogLines
	if os.Getenv("KHOIST_REFUSAL") != "" {
		ctrl.SetLogger(zap.New(zap.WriteTo(&lines)))
	} else {
		ctrl.SetLogger(ctrl.Log.WithSink(log.NullLogSink{}))
	}
	cfg := &rest.Config{Host: host, QPS: -1}
	r, _ := provisionedReconciler(t)
	mapper := r.RESTMapper()
	manager, err := ctrl.NewManager(provider.MetadataOnlyConfig(cfg), ctrl.Options{
		Scheme:                 r.Scheme,
		MapperProvider:         func(*rest.Config, *http.Client) (meta.RESTMapper, error) { return mapper, nil },
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
	})
	if err != nil {
		t.Fatal(err)
	}
	meter := &scaleCache{
		Client:  manager.GetClient(),
		seen:    map[string]bool{},
		deleted: map[string]bool{},
	}
	r.Client = meter
	engine, err := provider.NewEngineReader(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.SourceReader = manager.GetAPIReader()
	r.SourceProvider = &provider.Registry{
		Reader:       engine,
		LegacyReader: r.SourceReader,
		Mapper:       mapper,
	}
	r.ConnectorReader, err = connector.NewDeploymentReader(cfg)
	if err != nil {
		t.Fatal(err)
	}
	enabled := func(context.Context) bool { return true }
	r.EngineProvidersEnabled = enabled
	r.ConnectorsEnabled = enabled
	r.ContractsEnabled = enabled
	r.CompositionEnabled = enabled
	r.APIBackoffEnabled = enabled
	if os.Getenv("KHOIST_SCALE_WARM") == "true" {
		r.ObservationInterval = scalePoll
	}
	if err = r.SetupWithManager(manager); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- manager.Start(ctx) }()
	input := bufio.NewScanner(os.Stdin)
	output := json.NewEncoder(os.Stdout)
	for input.Scan() {
		profileScaleWorker(t, input.Text())
		select {
		case err := <-done:
			t.Fatalf("manager stopped: %v", err)
		default:
		}
		sample := meter.sample(t, input.Text() == "reset")
		sample.Logs = lines.n.Load()
		if err = output.Encode(sample); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if err = input.Err(); err != nil {
		t.Fatal(err)
	}
}
