---
title: Troubleshooting
description: Diagnose discovery, readiness, installation and API failures.
---

Start with the failing operation. A healthy registry page, ready controller pod or
valid declaration answers a different question from a successful product query.

## A product is missing or not ready

Inspect the intended namespace and object:

```bash
kubectl --namespace products get dataproduct harbour-observations -o yaml
kubectl --namespace products describe dataproduct harbour-observations
```

Check the Kubernetes name, conditions, reasons and observed generation.
A deleting product or an observation from an earlier generation cannot confirm readiness.
Check the source first, then the inputs, connector and contract probes.
Each independent condition can point to another problem.

| Observation                      | Next action                                                                |
|----------------------------------|----------------------------------------------------------------------------|
| Missing product or output        | Correct the reference or publish the named producer/output                 |
| `CrossNamespaceDependencyDenied` | Keep producer and consumer in the same namespace                           |
| `CompositionFeatureDisabled`     | Ask the operator to configure composition before requiring contract checks |
| `ContractIncompatible`           | Check the declared protocol and product version                            |
| `DependencyMetadataInvalid`      | Remove credentials, query strings and fragments from the producer links    |
| `DependencyUnavailable`          | Check controller access and Kubernetes API availability                    |
| `ProductDeleting`                | Stop using the product and check its owner if deletion stalls              |
| Source or publication not ready  | Inspect the independently owned source and publication metadata            |
| Connector or contract not ready  | Inspect the exact observer/probe Deployment and its current generation     |

Products with dependencies poll every 30 seconds by default. After repair, wait for a fresh observation.
A stopped controller or a refused status update can leave the last result visible.
The [product status guide](https://github.com/devantler-tech/khoist/blob/main/docs/product-status.md) covers retry
timing, optional events and readiness metrics.

Never copy Secret values into an issue or product resource.

## The registry works, but an API request fails

Call the approved product endpoint from the actual consumer's environment.
Check its contract, authentication, network policy and availability with the product owner.
The registry does not proxy that request or supply credentials.
The first quickstart server uses HTTP. The publication step starts a separate HTTPS server for the Harbour consumer.

## Discovery returns unavailable

Check whether the operator enabled `registryDiscovery.enabled`.
Dependency traces additionally need `registryLineage.enabled`.
Do not convert a disabled or failed response into an empty successful result.

## An upgrade rejects a field

Confirm the installed CRD matches the selected release:

```bash
kubectl get crd dataproducts.data.devantler.tech
kubectl explain dataproduct.spec --api-version=data.devantler.tech/v1alpha1
```

Helm does not upgrade existing CRDs from `crds/`. Follow the
[upgrade procedure](/guides/upgrade/) and review schema compatibility.
Do not delete the CRD to fix a field error.

## Report a reproducible problem

Open an [issue](https://github.com/devantler-tech/khoist/issues/new)
with the operation, expected result, actual result and release/chart identity.
Include a minimal declaration with public example URLs and redact credentials,
personal data and private infrastructure details.
