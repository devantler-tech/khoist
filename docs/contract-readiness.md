# Contract reachability

A healthy connector can still publish a broken contract link. Optional
`spec.contractChecks` make selected output contracts part of product readiness.
A separate `contract-probe` Deployment performs the network requests. The
controller only observes the Deployment through an exact-name, uncached GET.

The default-off OpenFeature `contract-readiness` flag controls controller
observation and probe execution. Flag retirement is tracked in [#101](https://github.com/devantler-tech/khoist/issues/101).
Products without checks retain their existing behavior. A product that declares
checks while observation is disabled reports `ContractFeatureDisabled` and is
not Ready.

## Deploy and select a probe

Apply the release's updated CRD before upgrading an existing Helm installation;
Helm does not upgrade CRDs from its `crds/` directory. Enable observation using
`contractReadiness.enabled=true`, or `CONTRACT_READINESS_ENABLED=true` when
running the controller directly.

The chart can deploy one independent probe per release. For example:

```yaml
image:
  digest: sha256:<verified-image-digest>
contractReadiness:
  enabled: true
contractProbe:
  enabled: true
  url: https://export.example.com/openapi.json
  targetCIDR: 192.0.2.10/32 # replace with the contract server's actual IPv4 address
  monitorPodLabels:
    app: contract-monitor
```

Install into an explicit non-default namespace. The chart requires an immutable
image digest, HTTPS on port 443, one explicit IPv4 `/32` egress destination and
nonempty monitor labels. DNS is limited to the cluster DNS Pods. Select a stable
address or maintain the policy when the host changes. Contracts requiring broader
or different network routing need an independently operated probe and an explicit
operator-reviewed policy. Monitor selectors select Pods in the probe namespace.

The probe has no Kubernetes API token or credential volume. Its nonroot container
has a read-only filesystem, dropped capabilities, CPU/memory bounds, and separate
liveness and readiness endpoints. The management Service publishes unready
addresses so authorized monitors can inspect failures. No public route is created.

The Deployment name is `<release>-contract-probe` (with the chart's usual name
truncation). Add its reference to the product in the **same namespace**:

```yaml
spec:
  contractChecks:
    - output: query
      resourceRef:
        apiVersion: apps/v1
        kind: Deployment
        name: export-contract-probe
```

See the [complete product example](examples/contract-checked-product.yaml).
Grant the controller only this Deployment's `get` permission using the
[scoped Role and RoleBinding](examples/contract-observer-rbac.yaml), replacing
the controller ServiceAccount name/namespace and Deployment name for your install.
Enablement itself adds no workload or Secret permissions. Up to eight distinct
outputs can be checked. Use a separate Deployment for each distinct contract URL.
Outputs with the same URL can share a probe. The controller reads that probe
once per reconciliation so a rollout cannot certify two targets at once.

## Binding and readiness

Each referenced Deployment must contain a `contract-probe` container with command
`[/contract-probe]`, no arguments, literal `CONTRACT_PROBE_URL` equal to the output's
current `contractUrl`, literal `CONTRACT_READINESS_ENABLED=true`, and an HTTP
`/readyz` probe on container port 8081. Secret/ConfigMap-derived target values are
not accepted. Changing a product URL invalidates the old probe binding until its
Deployment configuration and rollout catch up.

The controller requires every desired replica to be updated, ready and available,
with an observed generation equal to the current Deployment generation. A missing,
deleting, scaled-to-zero, stale or partially rolled out Deployment fails closed.
All checks share a five-second Kubernetes observation deadline. The default poll
interval is 30 seconds. Set `OBSERVATION_INTERVAL` on the controller to a duration
from `1s` to `30s`. Detection also includes kubelet readiness and Deployment status
propagation, so 30 seconds is not an end-to-end availability guarantee.

`ContractsReady` refreshes independently of connector, source and dependency
failures. Any failed selected check prevents aggregate `Ready`, which the registry
and downstream composed products consume. The controller stops at the first
failed selection. Fix it and check the next poll for another failure. Inspect
the probe's management endpoint for network errors. Removing all checks removes
the condition. Deleting a product leaves its probes alone. Registry descriptors
omit private probe references.

| `ContractsReady` reason              | What to do                                                                          |
|--------------------------------------|-------------------------------------------------------------------------------------|
| `ContractsReady`                     | All selected probes passed. Check other conditions if the product remains unready.  |
| `ContractFeatureDisabled`            | Enable contract readiness in the controller and probes.                             |
| `ContractChecksInvalid`              | Select up to eight distinct outputs. Use a separate probe for each distinct URL.    |
| `ContractOutputNotFound`             | Match an output name and set its `contractUrl`.                                     |
| `ContractProbeInvalid`               | Name an `apps/v1` Deployment and omit the namespace.                                |
| `ContractProbeConfigurationMismatch` | Check the literal HTTPS URL, enabled flag, command and HTTP readiness probe.        |
| `ContractProbeAccessDenied`          | Grant the controller `get` on that Deployment in the product namespace.             |
| `ContractProbeNotFound`              | Create the named probe or correct the reference.                                    |
| `ContractProbeDeleting`              | Wait for a replacement or select another probe.                                     |
| `ContractProbeScaledToZero`          | Scale the probe to at least one replica.                                            |
| `ContractProbeStatusStale`           | Wait for the Deployment controller to observe the latest generation.                |
| `ContractProbeNotReady`              | Inspect the rollout, ready replicas and probe metrics.                              |
| `ContractProbeUnavailable`           | Check the Kubernetes API, read deadline and returned Deployment name and namespace. |

Operators own the probe image, workload and honest readiness reporting. Matching
the configuration prevents stale/mistaken bindings; it is not attestation against
a malicious operator. Keep probes independent of the connector. In particular,
probing a connector's public route from that connector's own readiness probe can
create a cycle in which Kubernetes removes the endpoint needed for recovery.

## Probe results and limits

The binary reads `CONTRACT_PROBE_URL` once from operator configuration. The chart
and controller reject `$(...)` expansion and `$$` collapsing in URLs so the checked target
stays literal; percent-encode those characters if they belong in a URL path. It accepts
HTTPS URLs without embedded credentials, query strings or fragments, verifies
certificate chains and hostnames, disables ambient proxies, and refuses redirects.
There is no URL parameter, Kubernetes lookup or authentication support. Requests
are GET-only with identity encoding, a five-second deadline, one concurrent fetch,
a 16 KiB response-header limit and a one MiB response-body limit. Response bytes
are discarded and never copied to logs, status or metrics.

`/healthz` reports process health. `/readyz` returns 200 with `ContractReachable`
only for a complete, nonempty HTTP 200 response within those limits. A
`Content-Range` header or a non-identity encoding makes that response invalid.

| HTTP 503 reason                | What to do                                                                                |
|--------------------------------|-------------------------------------------------------------------------------------------|
| `FeatureDisabled`              | Enable the probe's readiness flag.                                                        |
| `ContractConfigurationInvalid` | Correct the configured HTTPS URL and restart the probe with the new value.                |
| `ContractUnavailable`          | Check the failure metrics for DNS, TLS, timeout, response status or interrupted transfer. |
| `ContractInvalidResponse`      | Serve one complete, nonempty document within the size limit and without compression.      |
| `ContractProbeBusy`            | Let the current check finish before starting another.                                     |
| `ContractProbeCancelled`       | Check the caller's timeout and try again.                                                 |

Unsupported methods, query parameters and request bodies are rejected without
fetching the contract. `/metrics` does not trigger a fetch and exposes:

- `contract_probe_ready`: latest completed result, zero before the first check;
- `contract_probe_last_observation_timestamp_seconds`: freshness of that result;
- `contract_probe_requests_total{result}`: counters using only fixed reason labels;
- `contract_probe_failures_total{stage,reason,http_status}`: completed
  `ContractUnavailable` results separated into request, rejected status and response-body failures.

Failure stages are `request`, `status` and `body`. The reason is one of `dns`,
`timeout`, `tls`, `connection_reset`, `connection_refused`, `unexpected_eof`,
`eof`, `http_status` or `other`. DNS includes typed DNS timeout errors; other
timeouts retain `timeout`. TLS identifies typed certificate-verification and
TLS-record errors; unclassified errors remain `other`. A rejected response has
reason `http_status`. HTTP status labels retain only codes 100–599; `none` means
no response was received, and `other` bounds nonstandard codes. No error text,
response content or target address is used as a label. Readiness reasons and
request limits are unchanged, and the probe adds no retry.

Counter series appear when their first event is recorded. Inspect raw counts as
well as changes: an increase query can miss an event already present in the
series' first sample. Counts reset with the process; bind comparisons to the
same running Pod instance and confirm observation freshness before judging recovery.

A metrics scrape observes the completed result, timestamp, result counter and
failure diagnostics as one snapshot, including when it overlaps publication of a new result.
A busy or caller-cancelled request does not replace the last completed result or
its timestamp. A probe's own upstream timeout remains a completed failure. Readiness evaluates
fresh network access; metrics describe the last completed observation.

Reachability is from the probe's network vantage point. It proves neither protocol
schema conformance nor universal internet availability, and it does not establish
data API health. Publish a public contract when using this credential-free probe;
authenticated contracts need a separately designed adapter. Platform owns
production activation and its route/policy acceptance. The required disposable
Kubernetes suite is a controlled integration proxy, not production rollout proof.

[ADR 0005](adr/0005-independent-contract-reachability.md) records the design.
