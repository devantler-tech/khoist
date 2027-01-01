# KHoist Helm chart

Describe a team's data products as Kubernetes resources and give consumers one place to find them.
The chart installs the `DataProduct` custom resource definition, the KHoist controller, and its
read-only registry.

## Install on an existing cluster

Use Kubernetes 1.35 or newer. You need Helm, kubectl, and permission to install the CRD and
controller RBAC. For a shared cluster, follow the
[installation guide to choose and verify a signed release](https://khoist.devantler.tech/start/installation/#choose-and-verify-a-release).

For a first installation of the latest release:

```bash
helm install data-product-controller \
  oci://ghcr.io/devantler-tech/charts/khoist \
  --namespace data-product-system --create-namespace \
  --wait --timeout 5m
```

## Publish your first data product

Follow the [first product walkthrough](https://khoist.devantler.tech/start/installation/#add-a-first-product)
to open the registry and publish a sample declaration. To try the workflow without a cluster,
run the [local Linux quickstart](https://khoist.devantler.tech/start/quickstart/#publish-and-query-locally).
