# Registry workspace

The registry serves a web page that lists data products and shows one product in detail. It is on by
default on the registry listener; public routing is opt-in.

Products publish named API endpoints and standard contracts. Consuming applications
own their UIs; the registry does not embed product pages, execute publisher code or
query published endpoints automatically. See [the architecture decision](adr/0023-api-only-product-integration.md).

Search products by name, description, owner or namespace, and filter by controller-reported
readiness. Select a product to inspect its owner, version, published data interfaces and input
lineage. **Open API** and **View contract** open the publisher's HTTPS endpoints in a separate
tab. A readiness indication describes the controller's observation; it does not grant data access
or promise that an endpoint is reachable. **Refresh products** withdraws the old
descriptor and reloads the inventory. With discovery enabled, an explicit product
link is reread before its current metadata is shown.

The Harbour API serves fixed synthetic observations with station, UTC observation time, temperature
and salinity. Consumers can select a station with the `station` query parameter. Use the workspace's
**Open API** and **View contract** links to open the published interfaces explicitly.

The optional [KSail release product](ksail-releases.md) displays real published versions,
UTC dates and channels from GitHub. Its filters use the loaded public API page, and **Refresh
releases** makes one credential-free source read. It shares the independent reference workload;
the controller receives no release records. The workload serves its release interfaces without
an opt-in switch. Optional catalogue publication is default-off and activated through
deployment-owned chart values; unlisting the product does not withdraw its direct interfaces.

The registry and independent release browser use content-addressed scripts and styles. Their HTML is not
cached, so upgrades load the matching assets even when a browser or CDN retains an older release.

The sample's `PUBLIC_BASE_URL` declares the HTTPS address under which its endpoints are published.
The chart derives this address from its shared-host route, or accepts
`demoProduct.publicBaseURL` for a separate host. Values contain an exact HTTPS origin and an optional
path prefix of letters, digits, underscores and hyphens, without a trailing slash. Request and
forwarded host headers never select that address. The independent release browser connects only
to the fixed public GitHub release API.

The registry validates public metadata and exposes only explicit, credential-free
HTTPS interface links. Its browser policy denies frames and permits connections
only to its own API. It passes no bearer token, Secret or Kubernetes identity to
publishers, and never imports their JavaScript.

The chart publishes named API interfaces. The served CRD omits `spec.ui`, and historical
descriptor fields remain readable. Follow the [upgrade and rollback guide](https://khoist.devantler.tech/guides/upgrade/)
when updating a cluster. Use the independent [publisher-review application](publisher-preflight.md)
for offline report inspection.

The workspace offers System, Light and Dark appearance with an orange accent.
An explicit choice stays in browser storage when available; denied storage does
not prevent discovery or inspection. Workspace appearance does not send product
messages, contact publishers or change selected metadata. Consumer applications
own their own appearance and data-access policy.

The sample API and independent publisher hosts handle SIGTERM and interrupt by closing
their listeners and waiting up to ten seconds for active responses to finish.
They close remaining connections on timeout and exit unsuccessfully if shutdown
fails.

