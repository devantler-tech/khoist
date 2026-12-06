# API-only admission checkpoint

The `admission`-tagged acceptance verifies both migration stages on owned, disposable
Kubernetes API servers. Historical compatibility tests use the exact signed v8.0.0
and v9.0.15 chart schemas. The current CRD drops `spec.ui` from its sole served and
storage version, `v1alpha1`. Strict clients receive an unknown-field error.
Older clients using warning mode can submit the field, and the API server discards it.

Required CI exercises checksum-pinned Kubernetes **1.35.0** and **1.37.0** envtest
assets, covering the chart's minimum version and the current upper admission
checkpoint. The provider lifecycle profiles use Kubernetes **1.35.8**. The
checkpoint verifies actual persisted objects after create, replacement, JSON
and merge patch, server-side apply, metadata and status updates. Rejected
requests must have the expected validation cause and preserve stored state;
timeouts, transport failures and apply conflicts do not count as rejection.

The Stage 1 ratcheting cases preserve product UIDs, non-UI specifications, labels,
annotations and status. Apply cases inspect actual field ownership. Sole-owner omission
removes UI; a non-owner's omission retains it; shared ownership retains it until
the final owner omits the field. Reintroduction is then rejected. Explicit null
is checked through a fresh GET and must be absent. A whole-specification-rule
negative control demonstrates why that broader placement blocks unrelated
edits. Restoration of the original server schema must preserve the CRD identity
and accept legacy creation and UI edits again. The current schema test upgrades a
Stage 1 product with no UI declaration, restores the signed Stage 1 schema, and
reapplies the current schema. Both the old product and a product written after the
removal retain their UIDs, specifications and status at each transition.

The same tagged invocation checks the existing three-product publication example
through both offline API-only report formats. Normal chart and browser checks
retain the historical compatibility and independent publisher-review contracts.
Offline create validation does not predict update ratcheting or grant data access.

For a local run, download the official controller-tools envtest archive for the
chosen version and host architecture, verify its published checksum, and extract
it. Point the test at its absolute `controller-tools/envtest` directory:

```sh
ADMISSION_TEST_ASSETS=/absolute/path/controller-tools/envtest \
  ADMISSION_TEST_VERSION=v1.37.0 \
  go test -tags=admission -count=1 -timeout=600s -v ./tests/admission
```

Supported checkpoint versions are `v1.35.0` and `v1.37.0`. Missing assets or a
different running version fail the invocation. The fixture explicitly disables
existing-cluster mode, overrides ambient binary selection, and uses only the
configuration returned by its own API server. It never loads a user's kubeconfig.
Startup retries and shutdown use explicit process timeouts. The operation
deadline reserves time before the Go test alarm for schema recovery and shutdown;
normal test failures restore the owned original schema and stop the server.
Envtest also performs untimed setup, and its child processes have their own
process groups. Hosted-runner disposal is the backstop for a test alarm, an
unresponsive bootstrap binary or uncatchable process termination; the outer
command timeout alone does not prove child-process cleanup.

The required source lifecycle separately verifies the signed v9.0.15 image and
chart, installs that release, applies the candidate CRD explicitly, upgrades the
workloads, performs a real Helm rollback and restores the candidate. The existing
product retains its UID, full specification and status. Current readiness and source
queries must work at every phase. Helm rollback retains the candidate CRD.
The older v4/v5 metadata rollback tests use the verified v8 schema to test the
historical declaration and then restore the current schema.

The CRD-only step preserves the complete stored status exactly. During real
workload rollouts, condition transition timestamps may advance as availability
changes; every other status value remains equal, timestamps stay valid and do
not move backwards from the preceding phase, and readiness must reflect the
current generation. Complete status observations are retained alongside the comparison.

Apply the release CRD explicitly before upgrading workloads. Helm installs CRDs on
the first install and leaves them in place during upgrades and rollbacks.
[ADR 0024](adr/0024-retire-legacy-ui-declaration-within-v1alpha1.md) records the
production inventory and rollout requirements.
