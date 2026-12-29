package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsolatedControlPlane(t *testing.T) {
	t.Setenv("USE_EXISTING_CLUSTER", "true")
	t.Setenv("KUBEBUILDER_ASSETS", "/unrelated")
	t.Setenv("TEST_ASSET_KUBE_APISERVER", "/unrelated/server")
	dir := t.TempDir()
	server := controlPlane(dir)
	if server.UseExistingCluster == nil || *server.UseExistingCluster {
		t.Fatal("the example must always start its own server")
	}
	if server.ControlPlane.GetAPIServer().Path != filepath.Join(dir, "kube-apiserver") ||
		server.ControlPlane.Etcd.Path != filepath.Join(dir, "etcd") {
		t.Fatal("the example must only start the downloaded binaries")
	}
}

func TestLocalHarbour(t *testing.T) {
	dir := t.TempDir()
	server, err := harbour(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if _, err := os.Stat(filepath.Join(dir, "ca.crt")); err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Get(server.URL + "/api/observations?station=nordhavn")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != 200 {
		t.Fatalf("Harbour returned %d", response.StatusCode)
	}
}
