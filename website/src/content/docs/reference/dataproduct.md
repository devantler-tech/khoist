---
title: DataProduct
description: Find the versioned Kubernetes contract and the fields a publisher needs.
---

`apiVersion: data.devantler.tech/v1alpha1` and `kind: DataProduct` identify the resource.
The [delivered CRD](https://github.com/devantler-tech/khoist/blob/main/config/crd/bases/data.devantler.tech_dataproducts.yaml)
is the field and admission reference. Kubernetes can show the installed version:

```bash
kubectl explain dataproduct.spec --api-version=data.devantler.tech/v1alpha1
```

## Publisher fields

| Field                                  | Purpose                                                      |
|----------------------------------------|--------------------------------------------------------------|
| `metadata.name`, `metadata.namespace`  | Kubernetes lookup identity and namespace boundary            |
| `spec.id`                              | Public absolute product identity                             |
| `spec.name`, `spec.description`        | Human-readable public description                            |
| `spec.version`                         | Publisher's product-contract version                         |
| `spec.owner`                           | Public ownership metadata                                    |
| `spec.outputs`                         | Named query interfaces, protocol, HTTPS URL and contract URL |
| `spec.inputs`                          | Explicit same-namespace producer/output references           |
| `spec.source` and its engine selection | Optional externally owned source observation                 |

Use the [complete example](/examples/harbour-product.yaml) for a metadata-only API.
Read [composition](/guides/compose-products/) and the linked source-provider contract
before adding optional observations.

Starting with KHoist v10, the served CRD omits `spec.ui`. Consumer applications use
the named output APIs, and historical descriptors with legacy UI metadata remain
readable. See the [upgrade guide](/guides/upgrade/#remove-legacy-ui-declarations) before
upgrading an older installation.

## Public status

Conditions distinguish aggregate readiness, source, connector, contract and composition
observations. [Check the generation and reason](/troubleshooting/#a-product-is-missing-or-not-ready) before acting.
A current success confirms declared dependency checks. The product owner must verify query access separately.
KHoist does not place records, credential values or database query results in status.
