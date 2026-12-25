# Included features

Features marked default-off make no reads and publish nothing until an operator switches them on.
That is not the same as being ignored: a product that declares something a switched-off feature
would check, such as a source or a connector, stays not ready until the feature is on. The guides
linked on this page give each switch and its effect.

The current foundation provides:

- a namespaced `DataProduct` CRD with guarded HTTPS interfaces and stable URI identity;
- composition through named output references, with dependency-aware readiness conditions;
- default-off contract version checks, bounded cycle detection, and direct input lineage within a namespace in the API and UI;
- a default-off `provisioned-sources` feature that observes a provisioner-owned resource and its published connection Secret metadata;
- default-off, versioned engine selection with native CloudNativePG SQL, Percona Document and ArangoDB Graph observation, plus PostgreSQL JSONB and Apache AGE hybrid profiles;
- default-off connector Deployment observation, with full current-generation availability included in product and registry readiness;
- default-off contract reachability through independent probes, with URL-bound `ContractsReady` conditions and bounded network checks;
- a portable JSON descriptor registry at `/api/v1/products`;
- default-off [bounded discovery](registry-discovery.md) with a versioned descriptor schema, exact product lookup, namespace-scoped pages, public health dimensions, shared product links and offline descriptor handoff;
- default-off [dependency traces](dependency-traces.md) with transitive input diagnosis, separate contract and readiness states, upstream navigation and portable JSON export;
- a default-off DCAT 3 JSON-LD catalog at `/api/v1/catalog`, with explicit publisher opt-in and stable dataset, distribution, and service identities;
- a default-off [offline DSP catalog exporter](dsp-catalog.md) that combines DCAT snapshots with explicit provider services, transfer formats and offers;
- a default-off [publisher preflight command](publisher-preflight.md) that validates local manifests and previews public descriptors before GitOps publication;
- an API-only registry workspace that inspects public descriptors and exposes explicit standard interface links;
- inert validation of bounded legacy UI metadata, with no product-session runtime;
- an independently deployed harbour-observations example with its own OpenAPI contract and query API;
- a live [KSail release browser](ksail-releases.md) with optional catalogue publication, its external public query contract and bounded, credential-free reads;
- an opt-in, Secret-backed HTTPS JSON export connector with a read-only API, OpenAPI contract, probes, and metrics;
- an opt-in [PostgreSQL product](sql-product.md) that serves one table through a read-only HTTPS API with an OpenAPI contract;
- an opt-in [composed product](composed-product.md) that serves two products in one complete answer;
- a Helm chart containing CRDs, least-privilege RBAC, hardened workloads, services, and optional Gateway API routing. Leader election uses release-local Leases and core Event create/patch permissions; it grants no cluster-wide Event access.

Provisioned sources use delegated provisioning: an external controller owns infrastructure and credentials. The versioned `crossplane/v1` observer checks readiness and connection publication without creating resources or reading Secret values. See the [provisioned-source guide](provisioned-sources.md) for its contract, scoped access, enablement, and limitations.

The [engine-provider guide](engine-providers.md) explains typed source selection, the
application publication contracts, independent `SourceReady` status, scoped permissions and
rollout gates. Database lifecycle remains externally owned. Required disposable-cluster acceptance
exercises SQL/native, Document/native, Graph/native, Document/hybrid and Graph/hybrid queries,
read-only grants, credential rotation, recovery and retained data. PostgreSQL hybrid products use
JSONB and AGE query contracts rather than MongoDB or ArangoDB protocols; production activation
remains a separate operator decision.

Connector workloads remain independently owned. The `deployment/v1` observer reads one named Deployment in the product's namespace and publishes `ConnectorReady` alongside aggregate readiness. See the [connector-readiness guide](connector-readiness.md) for flag enablement, narrowly scoped RBAC, an authored product example, and rollout semantics.

The [HTTP source guide](http-source.md) describes the independently deployed reference connector,
its credential and network boundaries, and its default-off release gate. It does not register a
DataProduct or imply controller-observed connector health.

The [contract-readiness guide](contract-readiness.md) describes independent contract probes,
selected output checks, scoped observation, metrics, and failure recovery. Network fetching stays
outside the controller; probe configuration must match each selected output's current contract URL.

The [composition guide](composition.md) covers declared version compatibility,
cycle diagnosis, observed lineage, and a three-product example. Composition is
control-plane observation; independently operated workloads perform data queries
and transformations.

The [DCAT catalog guide](dcat-catalog.md) describes publication for independent
catalog consumers. Set the `data.devantler.tech/dcat-type: Dataset` annotation only
when a product describes one logical dataset and every named output provides
access to a representation of it. Enable the separate `dcatCatalog.enabled` chart
flag and supply `dcatCatalog.id` to publish the catalog. Discovery grants no access
to data and makes no availability claim. Production activation and flag retirement
are tracked in [#123](https://github.com/devantler-tech/khoist/issues/123).

Engine-specific provisioning, additional source adapters, schema-content compatibility, and data-space exchange remain [roadmap work](https://github.com/devantler-tech/khoist/issues/1).

This sentence contains a delibrate mispeling, and is never merged.
