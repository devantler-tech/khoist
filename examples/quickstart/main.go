// The quickstart script runs this helper in a private temporary directory.
// Only the demo API and a disposable Kubernetes control plane run here.
// The controller and the consumer remain separate processes.
package main

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/devantler-tech/khoist/internal/demoproduct"
	"k8s.io/client-go/util/cert"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

func controlPlane(dir string) *envtest.Environment {
	apiServer := &envtest.APIServer{Path: filepath.Join(dir, "kube-apiserver")}
	// This local API serves a small example. Bound request draining on exit,
	// and keep graceful-shutdown messages available in the launcher log.
	apiServer.Configure().Set("request-timeout", "15s")
	apiServer.Configure().Set("v", "1")

	return &envtest.Environment{
		UseExistingCluster: new(bool),
		ControlPlane: envtest.ControlPlane{
			APIServer:   apiServer,
			Etcd:        &envtest.Etcd{Path: filepath.Join(dir, "etcd")},
			KubectlPath: filepath.Join(dir, "kubectl"),
		},
		ControlPlaneStartTimeout: 2 * time.Minute,
	}
}

func harbour(dir string) (*httptest.Server, error) {
	chain, key, err := cert.GenerateSelfSignedCertKey("127.0.0.1", nil, nil)
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(chain, key)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "ca.crt"), chain, 0o600); err != nil {
		return nil, err
	}
	server := httptest.NewUnstartedServer(demoproduct.NewHandler())
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	server.Config.ReadHeaderTimeout = 5 * time.Second
	server.StartTLS()
	return server, nil
}

func run() (err error) {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)

	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if err := os.Mkdir("state", 0o700); err != nil {
		return err
	}
	api, err := harbour("state")
	if err != nil {
		return err
	}
	defer api.Close()
	cluster := controlPlane(dir)
	if _, err := cluster.Start(); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, cluster.Stop()) }()
	if err := os.WriteFile("state/config", cluster.KubeConfig, 0o600); err != nil {
		return err
	}
	// Signal readiness only after the kubeconfig and certificate exist.
	if err := os.WriteFile("state/url", []byte(api.URL+"\n"), 0o600); err != nil {
		return err
	}
	<-stop
	return nil
}

func main() {
	log.SetLogger(zap.New())
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "start local Harbour and Kubernetes:", err)
		os.Exit(1)
	}
}
