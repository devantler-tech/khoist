---
title: Try a data product
description: Query two sample observations, then publish the API in a temporary local registry.
---

Harbour serves two synthetic measurements. First, query the API and check a
declaration. Then publish the product on your machine and query it by name.

## Before you start

Install [Git](https://git-scm.com/downloads), [curl](https://curl.se/download.html)
and [Go](https://go.dev/doc/install) at the version in
[go.mod](https://github.com/devantler-tech/khoist/blob/main/go.mod) or newer.
The first build downloads Go dependencies. You need no existing cluster or account.

The publication step runs on Linux (amd64 or arm64). It also uses Bash, sed,
tar, gzip and sha256sum. You can run the earlier steps on other systems.

## Run the example API

In a terminal, run

```bash
git clone https://github.com/devantler-tech/khoist.git
cd khoist
go run ./cmd/demo-product --listen-address 127.0.0.1:18080
```

Wait for `starting demo data product`. Keep this terminal open.
The loopback address limits the example to your machine.
If port 18080 is occupied, choose another port and update the requests below.

## Read the observations

In a second terminal, run

```bash
curl --fail http://127.0.0.1:18080/api/observations
```

The response has an `items` array with stations `nordhavn` and `refshaleoen`.
Nordhavn has temperature `16.8` and salinity `14.2`.

Request one station and read the API contract.

```bash
curl --fail 'http://127.0.0.1:18080/api/observations?station=nordhavn'
curl --fail http://127.0.0.1:18080/openapi.json
```

The first response contains only Nordhavn. The second describes the
`/api/observations` operation.

## Check a product declaration

Return to the first terminal. Press `Ctrl+C` to stop the HTTP server.
Stay in the `khoist` directory and run

```bash
PUBLISHER_PREFLIGHT_ENABLED=true go run ./cmd/product-check --file website/public/examples/harbour-product.yaml
```

Expect `Validated 1 product(s)`. The checker reads the declaration offline.
Its example URLs are placeholders. Nothing has been published yet.

## Publish and query locally

Keep port 18982 free for the registry. In the same terminal, run

```bash
bash scripts/quickstart.sh
```

The script downloads and checks kubectl, the Kubernetes API server and etcd.
It starts a temporary control plane, the KHoist controller with discovery enabled
and an HTTPS copy of Harbour. It leaves your Kubernetes contexts alone.

The script fills in the local URLs in a copy of the declaration, checks it
and applies it in the `products` namespace. It waits for `Ready`. The consumer
reads the `observations` output from the registry and checks its address against
the server the script started. It then asks that server for Nordhavn.

Look for `Published products/harbour-observations` and the same Nordhavn record.
Open the registry at `http://127.0.0.1:18982` to inspect the product.
At the station prompt, type `refshaleoen` and press Enter. You should get just
that station. Press Enter on an empty line to stop the processes and remove
the temporary files. Go keeps its build and dependency caches.

To keep a product available to others, [install the controller](/start/installation/)
and [publish an API you operate](/guides/publish-an-api/).
