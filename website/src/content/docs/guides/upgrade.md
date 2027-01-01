---
title: Upgrade an installation
description: Update CRDs and immutable workloads while preserving product resources.
---

Choose and [verify the new release](/start/installation/#choose-and-verify-a-release)
before changing the installation. Record the current chart version, chart digest,
verified image digest and operator-owned values so you have a recovery path.
Review release notes for Kubernetes API and retained compatibility changes.
The current chart requires Kubernetes **1.35 or newer**. Confirm the selected release's
`kubeVersion` against your cluster before applying its CRD or upgrading workloads.

## Remove legacy UI declarations

When upgrading from KHoist v9 or earlier to v10 or later, remove `spec.ui` from your
GitOps definitions and reconcile those changes while the older CRD is still installed.
Keep the existing DataProducts and their identities. The v10 and later CRDs omit the field.

From the target cluster, use a Kubernetes identity that can list DataProducts across
all namespaces. List any remaining declarations by namespace and name:

```bash
set -o pipefail
kubectl get dataproducts.data.devantler.tech --all-namespaces -o json \
  | jq -r '.items[] | select(.spec | has("ui")) | [.metadata.namespace, .metadata.name] | @tsv'
```

Proceed only after the command succeeds and lists no products. Previously exported
version 1 descriptors with legacy UI metadata remain readable.

If your target release is v9, follow the
[v9 upgrade and recovery procedure](https://github.com/devantler-tech/khoist/blob/3d54a180f108b62e2eaf8c42a7d6e253456fe3ed/docs/ui-admission-upgrade.md).
That release retains the field so existing declarations can be removed before the v10 upgrade.

## Apply the delivered CRD

Helm installs files in `crds/` on first installation. It does not upgrade or delete
an existing CRD when you upgrade the chart.

Set the chart reference to the digest you verified, including the `sha256:` prefix.
Review the selected chart’s CRD, then apply it before upgrading workloads:

```bash
set -o pipefail
chart_ref='oci://ghcr.io/devantler-tech/charts/khoist@<verified-chart-digest>'
helm show crds "$chart_ref" | kubectl apply -f - && \
  kubectl wait crd/dataproducts.data.devantler.tech --for=condition=Established --timeout=60s
```

For v10 or later, read the installed CRD and confirm that the served `v1alpha1`
schema omits `spec.ui` and that `status.storedVersions` is still `["v1alpha1"]`.

## Upgrade workloads

Use the same verified chart reference with the verified image digest and your reviewed operator values:

```bash
helm upgrade '<existing-release>' "$chart_ref" \
  --namespace '<existing-namespace>' \
  --values '<reviewed-operator-values.yaml>' \
  --set-string image.digest='<verified-image-digest>'
```

An installation of a release up to v6.0.1 was made from the earlier chart address,
`oci://ghcr.io/devantler-tech/charts/data-product-controller`. It upgrades in place
from the address above. Workload names come from the release name, so they do not
change.

Keep the existing release name and namespace. Preserve routing, feature switches,
resource settings and access policy in the values file. Replace any saved image
override deliberately; review the effective values before applying the upgrade.

Check rollout, stored product identities and conditions. An unchanged pod count or
a successful Helm command alone does not prove that public APIs work.

## Verify and recover

Read the registry through the intended access path and query a product from its actual
consumer. Check that descriptions, ownership and non-UI fields remain intact.
Verify any optional feature your deployment enables.

For a failed workload upgrade, restore the recorded chart, digest and values through
your platform's deployment workflow. Handle schema recovery separately after reviewing
the old release's supported fields. Helm rollback leaves the installed CRD in place.
If schema recovery is needed, explicitly reapply the previous verified release's full
CRD and read it back. Preserve the existing CRD and DataProducts. The
[installed lifecycle reference](https://github.com/devantler-tech/khoist/blob/main/docs/installed-source-lifecycle.md)
explains the repository's controlled upgrade, rollback and retained-source evidence.
