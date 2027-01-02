---
title: Try a data product
description: Publish a sample data product in a temporary local registry and query it, without installing Go.
---

Harbour serves two synthetic measurements. Publish it on your machine as a data
product and query it by name. Everything runs locally: you need no cluster and no account.

## Before you start

You need Linux on amd64 or arm64, with Bash, curl, sed, tar, gzip and sha256sum.
The registry uses port `18982` on your machine by default. If it is occupied,
[choose another port](#use-a-different-registry-port).

If you only want to validate a YAML file, [check a product declaration](#check-a-product-declaration)
without Go or a cluster on macOS, Linux or Windows. To try the example API on any of those systems,
[run it from source](#run-the-example-api-from-source).

## Publish and query locally

Paste the whole block into Bash. It selects the archive for your Linux machine
from the pinned release. To use a different [KHoist release](https://github.com/devantler-tech/khoist/releases),
change `release` to a tag that includes both the archive and its `.sha256` file.

```bash
(
  set -e
  case "$(uname -sm)" in
    'Linux x86_64') architecture=amd64 ;;
    'Linux aarch64') architecture=arm64 ;;
    *)
      printf '%s\n' 'The prebuilt quickstart needs Linux amd64 or arm64. Try the source example below.' >&2
      exit 1
      ;;
  esac
  release=v12.2.2
  archive="khoist-quickstart-linux-${architecture}.tar.gz"
  base="https://github.com/devantler-tech/khoist/releases/download/$release"

  work=$(mktemp -d)
  trap 'rm -r -- "$work"' EXIT
  cd "$work"
  curl -fLO "$base/$archive"
  curl -fLO "$base/$archive.sha256"
  sha256sum --check "$archive.sha256"
  tar -xzf "$archive"
  bash quickstart.sh --prebuilt
)
```

Expect `OK` after the archive name. If the check fails, the block exits before
unpacking the archive. The block removes its downloads and extracted files when
it exits. The script downloads and checks kubectl, the Kubernetes API server and etcd.
It starts a temporary control plane, the KHoist controller with discovery enabled
and an HTTPS copy of Harbour. It leaves your Kubernetes contexts alone.

Look for `Published products/harbour-observations` and a record for the station Nordhavn,
with temperature `16.8` and salinity `14.2`.
Open the loopback registry address printed by the script to inspect the product.
At the station prompt, type `refshaleoen` and press Enter. You should get just
that station. Press Enter on an empty line to stop the processes and remove
the temporary files.

### What just happened

The script filled in the local URLs in a copy of the
[product declaration](https://github.com/devantler-tech/khoist/blob/main/website/public/examples/harbour-product.yaml),
checked it and applied it in the `products` namespace. It waited for `Ready`. The consumer
read the `observations` output from the registry and checked its address against
the server the script started. It then asked that server for the station.

To keep a product available to others, [install the controller](/start/installation/)
and [publish an API you operate](/guides/publish-an-api/).

### Use a different registry port

Choose an unused port from `1` to `65535`. For the source quickstart, run
`KHOIST_QUICKSTART_REGISTRY_PORT=18983 bash scripts/quickstart.sh` from your checkout.

For a downloaded quickstart bundle that supports port selection, run
`export KHOIST_QUICKSTART_REGISTRY_PORT=18983` in Bash before pasting the download
block. Bundles without port selection use `18982`. The script prints the address
to open. Run `unset KHOIST_QUICKSTART_REGISTRY_PORT` to restore the default for
later runs.

## Run the example API from source

This part works on Linux, macOS and Windows. Install [Git](https://git-scm.com/downloads),
[curl](https://curl.se/download.html) and [Go](https://go.dev/doc/install) at the version in
[go.mod](https://github.com/devantler-tech/khoist/blob/main/go.mod) or newer.
In a terminal or Windows PowerShell, run

```bash
git clone https://github.com/devantler-tech/khoist.git
cd khoist
go run ./cmd/demo-product --listen-address 127.0.0.1:18080
```

Wait for `starting demo data product`. Keep this terminal open.
The loopback address limits the example to your machine.
If port 18080 is occupied, choose another port and update the requests below.

## Read the observations

In a second terminal on Linux or macOS, run

```bash
curl --fail http://127.0.0.1:18080/api/observations
```

In Windows PowerShell, call the curl executable directly.

```powershell
curl.exe --fail http://127.0.0.1:18080/api/observations
```

The response has an `items` array with stations `nordhavn` and `refshaleoen`.
Nordhavn has temperature `16.8` and salinity `14.2`.

On Linux or macOS, request one station and read the API contract.

```bash
curl --fail 'http://127.0.0.1:18080/api/observations?station=nordhavn'
curl --fail http://127.0.0.1:18080/openapi.json
```

In Windows PowerShell, run

```powershell
curl.exe --fail 'http://127.0.0.1:18080/api/observations?station=nordhavn'
curl.exe --fail http://127.0.0.1:18080/openapi.json
```

The first response contains only Nordhavn. The second describes the
`/api/observations` operation.

## Check a product declaration

To check a declaration without installing Go, follow the download instructions for your system.

- [Mac with Apple Silicon or Intel](/guides/check-declarations/#check-files-on-a-mac-without-go)
- [Linux amd64 or arm64](/guides/check-declarations/#check-files-on-linux-without-go)
- [Windows amd64](/guides/check-declarations/#check-files-on-windows-without-go)

From a source checkout, press `Ctrl+C` in the first terminal if the example
HTTP server is running. Run the command from the `khoist` directory.

On Linux or macOS, run

```bash
PUBLISHER_PREFLIGHT_ENABLED=true go run ./cmd/product-check --file website/public/examples/harbour-product.yaml
```

In Windows PowerShell, paste the whole block. It restores the environment variable
after the checker exits.

```powershell
$previousPreflight = $env:PUBLISHER_PREFLIGHT_ENABLED
try {
    $env:PUBLISHER_PREFLIGHT_ENABLED = 'true'
    go run ./cmd/product-check --file website/public/examples/harbour-product.yaml
} finally {
    $env:PUBLISHER_PREFLIGHT_ENABLED = $previousPreflight
}
```

Expect `Validated 1 product(s)`. The checker reads the declaration offline.
Its example URLs are placeholders. Nothing is published by this check.

Before you change the file, let [your editor suggest fields and mark mistakes](/guides/check-declarations/#get-help-while-you-write).

## Publish from source

On Linux and Apple Silicon Macs, you can also build the programs of the first example yourself.
The first build downloads the Go dependencies and takes several minutes. In the same terminal, run

```bash
bash scripts/quickstart.sh
```

It works like the downloaded example. Go keeps its build and dependency caches.
