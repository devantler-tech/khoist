# KHoist

[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Artifact Hub](https://img.shields.io/endpoint?url=https://artifacthub.io/badge/repository/khoist)](https://artifacthub.io/packages/search?repo=khoist)

**Describe your team's data products as Kubernetes resources, and give everyone one place to find
them.**

A data product is a dataset or data service that a team publishes for others to use. With KHoist, a
team records who owns it, how to query it and what it depends on. A controller checks that the
dependencies exist and reports whether the product is ready. A read-only registry lists every
product for people and for tools.

<a href="https://khoist.devantler.tech/start/registry-demo/">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="website/src/assets/registry-dark.png">
    <img src="website/src/assets/registry-light.png" width="800" alt="Explore the KHoist registry sample with three products, including Coastal summary and its dependencies.">
  </picture>
</a>

*The registry showing the three products in [`composition.yaml`](docs/examples/composition.yaml),
with the optional dependency checks switched on. The
[consumer guide](https://khoist.devantler.tech/guides/consume-a-product/) shows how to find and query an output.*

KHoist handles descriptions only. Your data and credentials stay with the team that owns the product.

- **Try it:** [run the ready-to-run Linux example](https://khoist.devantler.tech/start/quickstart/#publish-and-query-locally)
  without Go or a cluster, or [run the example from source](#try-it-locally).
- **Use it:** [install the controller on a cluster](#install-on-a-cluster).
- **Learn it:** the [user guides](https://khoist.devantler.tech/) cover publishing, consuming,
  installing and troubleshooting.
- **Ask about it:** teach [your AI assistant](https://khoist.devantler.tech/guides/use-your-ai-assistant/)
  to describe, check and publish products with you.
- **Change it:** read the [contribution guide](CONTRIBUTING.md).

KHoist is evolving. Its Kubernetes API is `v1alpha1` and can still change.

## Try it locally

The repository includes an example data product, *Harbour observations*, that serves two made-up
measurements and the description of its API. You need Git, `curl`, and Go at the version in
[`go.mod`](go.mod) or newer. Start with the API. You can publish it locally
after you check the declaration.

```bash
git clone https://github.com/devantler-tech/khoist.git
cd khoist
go run ./cmd/demo-product --listen-address 127.0.0.1:18080
```

The first run downloads Go dependencies. Wait for `starting demo data product`.
If the error says port 18080 is in use, choose another port and use it below as well.

Keep `--listen-address 127.0.0.1`: without it, the example answers on every network your machine is
connected to.

In a second terminal, ask the example for one station's data:

```bash
curl "http://127.0.0.1:18080/api/observations?station=nordhavn"
```

```json
{"items":[{"station":"nordhavn","temperatureCelsius":16.8,"salinityPsu":14.2,"observedAt":"2026-08-29T12:00:00Z"}]}
```

The API description that other tools read is at `http://127.0.0.1:18080/openapi.json`. Press `Ctrl+C`
in the first terminal to stop the example.

### Check a product description

You can check product descriptions before any cluster is involved. Install the checker with
[Homebrew on macOS or Linux](https://khoist.devantler.tech/guides/check-declarations/#check-files-with-homebrew),
or download a released archive for
[Linux](https://khoist.devantler.tech/guides/check-declarations/#check-files-on-linux-without-go),
[a Mac with Intel or Apple Silicon](https://khoist.devantler.tech/guides/check-declarations/#check-files-on-a-mac-without-go),
or [Windows](https://khoist.devantler.tech/guides/check-declarations/#check-files-on-windows-without-go)
without installing Go.

If you are working from source, run this from the `khoist` folder to check the file behind the picture above:

```bash
PUBLISHER_PREFLIGHT_ENABLED=true go run ./cmd/product-check \
  --file docs/examples/composition.yaml
```

```text
Validated 3 product(s): declarations only; live readiness and access remain unverified.
Required operational features: composition
```

A pass says that the descriptions are well formed and fit together, not that the products are running
or reachable. The [publisher guide](docs/publisher-preflight.md) covers the released command,
namespace selection and exit codes.

### Publish and query locally

On Linux (amd64 or arm64), follow the [local publication guide](https://khoist.devantler.tech/start/quickstart/#publish-and-query-locally).
It downloads a ready-to-run example, so you need neither Go nor a cluster. The example starts a temporary
Kubernetes API server, registers an HTTPS copy of Harbour and queries Nordhavn. Press Enter at the prompt to clean up.
To build the same example from the checkout, run `bash scripts/quickstart.sh`.

## Data product contract

```yaml
apiVersion: data.devantler.tech/v1alpha1
kind: DataProduct
metadata:
  name: harbour-observations
spec:
  id: https://data-products.example.com/products/harbour
  name: Harbour observations
  description: Queryable temperature and salinity observations.
  version: v1.0.0
  owner:
    name: data-platform-team
  outputs:
    - name: observations
      protocol: OpenAPI
      url: https://data-products.example.com/products/harbour/api/observations
      contractUrl: https://data-products.example.com/products/harbour/openapi.json
      mediaType: application/json
```

Save this example as `product.yaml`. In the [checker command](#check-a-product-description),
use `--file product.yaml --namespace products`. The file omits the namespace.

Another product composes this output without copying its data:

```yaml
spec:
  inputs:
    - name: harbour
      productRef:
        name: harbour-observations
        output: observations
```

The custom resource is control-plane metadata. Product data and credentials do not belong in the Kubernetes API. Credentials remain in Secrets consumed directly by provisioner or connector workloads.

## What is included

- **Descriptions:** a `DataProduct` resource with an owner, a version, named outputs and a stable identity.
- **Dependencies:** a product can use another product's output, and is ready only when that product is.
- **Registry:** a web page and a JSON API that list the products. [What the page shows](docs/registry-workspace.md).
- **Checks before you publish:** a command that validates descriptions on your own machine.
- **Optional checks and exports:** version compatibility, database and connector readiness, dependency
  traces, and DCAT 3 and Dataspace Protocol catalogs. They stay off until an operator turns them on.

[Included features](docs/included-features.md) describes each one, its limits and its guide.

## Install on a cluster

This part changes a Kubernetes cluster, so use one you are allowed to change. You need Helm,
`kubectl` access and Kubernetes **1.35 or newer**.

This installs the newest release, with the exact controller image that was published with it. If KHoist is
already installed, follow the [upgrade guide](https://khoist.devantler.tech/guides/upgrade/) instead:

```bash
helm install data-product-controller \
  oci://ghcr.io/devantler-tech/charts/khoist \
  --namespace data-product-system \
  --create-namespace \
  --wait
```

If this first install fails, for example because an image downloads slowly, remove the failed attempt and
run the command again. Never do this if KHoist already worked here, because it removes KHoist:

```bash
helm uninstall data-product-controller --namespace data-product-system
```

Then open the registry on your own machine at `http://127.0.0.1:8081`:

```bash
kubectl --namespace data-product-system port-forward service/data-product-controller 8081:80
```

Keep the port-forward open. In a second terminal, run `kubectl create namespace products` if needed.
Then add an example product and select **Refresh products**.

```bash
kubectl apply -f https://khoist.devantler.tech/examples/harbour-product.yaml
```

*Harbour observations* appears with its owner, version and API links. Those links are placeholders
and do not open. Press `Ctrl+C` in the first terminal. Remove the example with
`kubectl --namespace products delete dataproduct harbour-observations`, then
[publish your own API](https://khoist.devantler.tech/guides/publish-an-api/).

- **Public address:** optional, through a Gateway API listener that you already run. Set
  `route.enabled=true` and `route.host`; your platform owns sign-in and access rules.
- **A fixed release:** add `--version` with the release number without its `v`, for example `--version 11.5.0`.
  Releases up to v6.0.1 use an older name: replace `charts/khoist` with `charts/data-product-controller`.
- **Before production:** [check the signatures](docs/release-acceptance.md#check-one-signature-by-hand)
  of the release you chose.
- **Image version:** without `image.digest` or `image.tag`, a published chart from v11.0.1 uses the
  image digest of its own release; older charts use their version tag. `image.digest` wins over
  `image.tag`. The optional HTTP source always needs `image.digest`.
- **Upgrades:** Helm does not update an existing CRD. Follow the
  [upgrade guide](https://khoist.devantler.tech/guides/upgrade/), which also covers releases from before
  the rename to KHoist.

## Contributing

The [contribution guide](CONTRIBUTING.md) describes a first documentation change, the checks you can
run without a cluster and how to regenerate the generated files. [AGENTS.md](AGENTS.md) holds the
detailed architecture boundaries.

KHoist is made by [Devantler Tech](https://devantler.tech/), a small software business in Denmark. We
also build [web apps](https://devantler.tech/web-apps/) and
[integrations](https://devantler.tech/integrations/) for others at a fixed price.

## Design

[ADR 0001](docs/adr/0001-portable-data-product-control-plane.md) records why the Kubernetes resource stays a small control-plane profile and how products remain portable. [ADR 0002](docs/adr/0002-delegated-provisioned-sources.md) defines delegated source ownership and observation.
[ADR 0003](docs/adr/0003-read-only-http-source-connector.md) defines the reference connector's data-plane and credential boundaries.
[ADR 0008](docs/adr/0008-dcat-catalog-projection.md) defines the opt-in DCAT projection and its bounded, metadata-only publication contract.

[ADR 0009](docs/adr/0009-offline-dsp-catalog-export.md) defines the offline DSP catalog profile. It exports provider-supplied policies without implementing negotiation, enforcement or transfer.

[ADR 0010](docs/adr/0010-versioned-engine-provider-observation.md) defines engine dispatch and admission while preserving delegated source ownership.

[ADR 0017](docs/adr/0017-postgresql-model-publications.md) defines dedicated JSONB and AGE
publications and the required real PostgreSQL lifecycle acceptance.

The vocabulary is informed by the [Open Data Mesh Data Product Descriptor Specification](https://dpds.opendatamesh.org/), [W3C DCAT 3](https://www.w3.org/TR/vocab-dcat-3/), [OpenAPI](https://spec.openapis.org/oas/), [AsyncAPI](https://www.asyncapi.com/docs/reference/specification/v3.0.0), and the [Eclipse Dataspace Protocol](https://github.com/eclipse-dataspace-protocol-base/DataspaceProtocol).
This release does not claim full conformance with those standards.
