---
title: Export a dataspace catalog
description: Export a Dataspace Protocol catalog from a local KHoist snapshot and provider bindings.
---

## Export the example

Use a checkout of KHoist v12.0.0 or newer and the Go version specified in its
`go.mod`. To check out v12.0.0, run

```bash
git clone --branch v12.0.0 --depth 1 https://github.com/devantler-tech/khoist.git
cd khoist
```

From the checkout root, export the bundled synthetic snapshot and bindings.
Go may download its toolchain or dependencies on the first run. The exporter
itself runs offline, with no cluster, provider connection or credentials.

```bash
go run ./cmd/dsp-catalog \
  --catalog docs/examples/dsp-catalog/catalog.json \
  --bindings docs/examples/dsp-catalog/bindings.json > dsp-catalog.json
```

Open `dsp-catalog.json` and look for the **Harbour observations** dataset.
Its `hasPolicy` array contains the offer `urn:example:harbour-offer`.
The example uses placeholder service addresses.

## What the export describes

The output is a Dataspace Protocol (DSP) 2025-1 catalog in JSON-LD. It includes
metadata for the datasets and outputs selected by the bindings, along with the
offers supplied by the provider. Verify access and service availability with the
provider, who handles DSP requests, contract negotiation, authorisation, policy
enforcement and data transfer.

The [catalog export reference](https://github.com/devantler-tech/khoist/blob/main/docs/dsp-catalog.md)
covers supported bindings, running the verified release image and upgrading
existing export jobs.
