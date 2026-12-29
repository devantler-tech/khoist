---
title: Registry HTTP API
description: Identify metadata routes and the capabilities needed to use them.
---

Registry endpoints return public descriptions. They do not execute queries, return
product records or grant permission to use a published URL.
Deployment authentication and access policy are owned by the platform.

| Route                                             | Purpose                          | Required optional capability   |
|---------------------------------------------------|----------------------------------|--------------------------------|
| `GET /`                                           | API-only registry workspace      | None                           |
| `GET /api/v1/products`                            | Existing product-list projection | None                           |
| `GET /api/v1/workspace-config`                    | Discovery and lineage settings   | None                           |
| `GET /api/v2/products`                            | Bounded descriptor discovery     | Registry discovery             |
| `GET /api/v2/search`                              | Search the product watch         | Registry discovery             |
| `GET /api/v2/products/{namespace}/{name}`         | One public descriptor            | Registry discovery             |
| `GET /api/v2/schema`                              | Discovery and descriptor schemas | See discovery reference        |
| `GET /api/v2/products/{namespace}/{name}/lineage` | Bounded dependency trace         | Registry discovery and lineage |
| `GET /api/v1/catalog`                             | DCAT catalogue                   | DCAT catalogue                 |

## Search the inventory

For more than 100 products, enable registry discovery. If the response to
`GET /api/v2/products` includes `X-Khoist-Search: v1`, try
`GET /api/v2/search?owner=marine&kind=GraphQL`. Use `q` for a word,
`owner` for an owner name and `kind` for an output protocol. Add
`readiness=unready` to include only products without a current Ready result.

Follow `continue` with the same filters. Search returns up to 16 entries per
page from the product watch. It can lag after an outage. Use an exact read
to check a product and the paged products endpoint for a consistent snapshot.
Send `Accept-Encoding: gzip` to reduce larger replies.

## Select a named output

Registry responses omit legacy product UI metadata. The removed `/api/v1/ui-config`
returns `404`; use `/api/v1/workspace-config` for the two current capability settings.
Historical v1 descriptors and publisher reports keep their optional legacy `ui` field.

Use the descriptor's output name and standard contract in your application.
Keep metadata validation separate from endpoint approval and query execution.
The [consumer guide](/guides/consume-a-product/) demonstrates that boundary.

## Handle incomplete observations

A disabled capability is not an empty successful catalogue. Invalid, oversized or
unreadable metadata can be rejected or explicitly omitted from discovery.
Do not treat an incomplete scan as proof that a product is absent.

The [discovery reference](https://github.com/devantler-tech/khoist/blob/main/docs/registry-discovery.md)
defines query parameters, response shapes, limits and HTTP failures.
The [dependency-trace reference](https://github.com/devantler-tech/khoist/blob/main/docs/dependency-traces.md)
defines partial branches and lineage requirements.
