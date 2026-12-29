# Registry workspace

The registry serves a web page that lists data products and shows one product in detail. It is on by
default on the registry listener; public routing is opt-in.

Products publish named API endpoints and standard contracts. Consuming applications
own their UIs; the registry does not embed product pages, execute publisher code or
query published endpoints automatically. See [the architecture decision](adr/0023-api-only-product-integration.md).

Enable [paged discovery](registry-discovery.md) for inventories larger than
100 products. It also adds the **Owner** and **Output kind** filters, a way back
to your place in the list and a button that copies an API address. Search for a
word or part of an owner name. Use **Output kind** to find products that publish
a particular protocol. Choose **Not ready** to
include stale and unobserved products. Check the scope note when browsing an
older registry. It may search only the loaded pages. Apply a namespace to
narrow the inventory. **Clear filters** keeps that namespace.

Press Tab to reach a product and Enter to inspect it. Check the readiness
explanation and individual checks. **Copy API URL** copies the published
address. If the browser blocks copying, use the selected text. **Open API**
and **View contract** open the publisher's HTTPS endpoints in a separate tab.
A readiness observation grants no access and cannot guarantee reachability.

Use **Back to products** to resume at the same card and filters. At most
48 cards appear together. **Previous products** and **Next products** revisit
loaded results. **Load more products** requests another page. **Refresh
products** withdraws the old descriptor and reloads the inventory. With
discovery enabled, selecting a product reads its current metadata again.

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
