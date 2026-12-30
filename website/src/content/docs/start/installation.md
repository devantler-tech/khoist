---
title: Install the controller
description: Install the signed Helm distribution in an existing Kubernetes cluster.
---

To see what KHoist does first, [run the ready-to-run example](/start/quickstart/#publish-and-query-locally).
It publishes a sample data product and queries it on your Linux machine, without Go or a cluster.

Use a cluster you are authorised to change. You need Helm, kubectl, access to the
container registry and permission to install the DataProduct CRD and controller RBAC.
The current chart requires Kubernetes **1.35 or newer**. Check the selected release's
`kubeVersion` before installing; individual source operators have their own supported versions.

## Install the newest release

This is for a first installation. If KHoist is already installed, [upgrade it](/guides/upgrade/) instead.
For a cluster that others depend on, [choose and verify a release](#choose-and-verify-a-release) first.

```bash
helm install data-product-controller \
  oci://ghcr.io/devantler-tech/charts/khoist \
  --namespace data-product-system --create-namespace \
  --wait --timeout 5m
```

If this first install fails, for example because an image downloads slowly, remove the failed attempt and
run the command again. Never do this if KHoist already worked here, because it removes KHoist:

```bash
helm uninstall data-product-controller --namespace data-product-system
```

The chart installs the exact controller image that was published with it, so you do not need to look
up an image digest. The registry has no public address until you add one.

The registry is available by default. Optional observation and discovery capabilities
remain off unless you explicitly enable them. See [configuration](/reference/configuration/).

## Open the registry locally

```bash
kubectl --namespace data-product-system port-forward \
  service/data-product-controller 8081:80
```

Open `http://127.0.0.1:8081`. A successful port-forward and page response establish
that you can reach the registry; they do not establish the health of any product API.
Keep this terminal open while you add the product.

## Add a first product

In a second terminal, create the namespace if it does not exist.

```bash
kubectl create namespace products
```

Then add the example product.

```bash
kubectl apply -f https://khoist.devantler.tech/examples/harbour-product.yaml
```

Select **Refresh products** in the registry. *Harbour observations* appears with
its owner, version and API links. The links are placeholders.
Remove the example.

```bash
kubectl --namespace products delete dataproduct harbour-observations
```

Stop the port-forward with `Ctrl+C` in the first terminal.
You can now [publish your own API](/guides/publish-an-api/).

## Choose and verify a release

For a cluster that others depend on, choose the release yourself and check it first.
Add `--version` to the install command with the number of a
[release](https://github.com/devantler-tech/khoist/releases), without its `v`: release `v11.5.0` is
`--version 11.5.0`. To see a chart's details before installing it:

```bash
helm show chart oci://ghcr.io/devantler-tech/charts/khoist --version 11.5.0
```

Then follow the [released artifact verification procedure](https://github.com/devantler-tech/khoist/blob/main/docs/release-acceptance.md).
Controller images and charts have different signing identities; verifying one does not verify the other.

Charts before v11.0.1 name their image by version. To install the image you verified with one of those,
also set `image.digest` to its complete digest, including the `sha256:` prefix. Releases up to v6.0.1 keep
the earlier `data-product-controller` name: replace `charts/khoist` with `charts/data-product-controller`.

## Make the registry public

Public routing is optional. If you enable `route.enabled`, configure its Gateway
listener, hostname, authentication and access policy through your platform.
KHoist's registry is cluster-wide and is not a tenant-filtered catalogue.

## Plan upgrades and removal

Read [upgrade an installation](/guides/upgrade/) before changing versions:
Helm does not upgrade an existing CRD from a chart's `crds/` directory.
Uninstalling the release removes its chart-owned workloads. Helm retains the CRD;
deleting that CRD yourself also deletes its stored custom resources.
