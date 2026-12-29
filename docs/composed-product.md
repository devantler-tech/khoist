# Build a product from two others

The optional `composed-product` workload reads two published products and serves both in one read-only
HTTPS answer with its own contract. It is absent from default chart installations.

## The contract

| Path                | Answer                                                                 |
|---------------------|------------------------------------------------------------------------|
| `GET /api/summary`  | `{"rows":[{"id":"…","value":"…"}],"export":…}`                         |
| `GET /openapi.json` | The OpenAPI 3.1 description of that response                           |
| `GET /healthz`      | 200 while the process runs, whether or not the producers are reachable |

- **`rows`** comes from a product that answers like the [PostgreSQL product](sql-product.md).
- **`export`** is the other product's JSON value, unchanged, for example from the
  [HTTP source](http-source.md).

The answer is complete or it is a `503`. If one producer is unavailable, too slow, larger than 1 MiB
or no longer matches the contract, callers never receive the other half alone. The log names the
failing input and a reason, without addresses or data.

For `input=rows` or `input=export`, check that producer's availability and response.
It must send one `Content-Type: application/json`, no `Content-Encoding` and no
`Content-Range`, even with status 200. For `input=both`, check the deadline and make sure
the shared CA path resolves to a readable, regular file if configured.
Each request has five seconds for both reads, including the wait for
one of four slots. A failed read cancels the other. The next request tries both again.
The health endpoint checks the process only.

The rows producer must send `rows` once and each row must have exactly one `id` and
one `value`. Check the spelling, case and types of these fields. Extra fields are ignored.
Query parameters give `400`, and any method other than GET gives `405`.

## What you provide

- **Two producers with HTTPS addresses.** The workload calls only their published APIs. It accepts no
  unencrypted address, follows no redirect and sends no credentials. The HTTP source serves plain HTTP
  inside the cluster, so use the HTTPS address you publish it at.
- **A certificate** in a Secret with `tls.crt` and `tls.key`, naming the Service
  `<release>-composed-product.<namespace>.svc.cluster.local`.
- **The producers' CA certificate** in a Secret with `ca.crt`, only when a private CA signed their
  certificates. It then replaces the system's trusted roots for both producers.
- **A network plugin that enforces NetworkPolicy.** `producerEgress` lists the only destinations the
  workload can reach besides DNS.
- **Consumers in the release namespace.** Only pods there with the consumer labels can reach the API.

## Switch it on

```yaml
composition:
  enabled: true
composedProduct:
  enabled: true
  rowsURL: https://berths.example.com/api/rows
  exportURL: https://visitors.example.com/api/data
  producerEgress:
    - to:
        - ipBlock:
            cidr: 192.0.2.10/32
      ports:
        - port: 443
          protocol: TCP
  tlsSecretName: harbour-summary-tls
  consumerPodLabels:
    app: trusted-consumer
```

Then declare the product and its two inputs with the contract versions it supports, as in the
[example](examples/composed-product.yaml). KHoist shows the lineage, and marks the product as not ready
when a producer publishes an incompatible version. See [composition](composition.md) for those rules.

To stop publishing, set `composedProduct.enabled=false` and delete the composed product. Both
producers keep running.
