---
title: Check declarations
description: Validate one or more product manifests locally before publishing.
---

`product-check` reads explicitly named YAML or JSON files. It uses the delivered CRD
to check declarations and can produce public descriptor previews and dependency findings.
It does not contact Kubernetes, follow links, read Secrets or apply resources.

## Get help while you write

An editor that uses the [YAML language server](https://github.com/redhat-developer/yaml-language-server)
can suggest field names, explain them and mark a wrong value. In VS Code, install the
[YAML extension](https://marketplace.visualstudio.com/items?itemName=redhat.vscode-yaml). Then make this
the first line of your file:

```yaml
# yaml-language-server: $schema=https://khoist.devantler.tech/schemas/dataproduct-v1alpha1.json
```

The [example declaration](/examples/harbour-product.yaml) already has the line. To see a suggestion,
add an empty line under an output and ask for completions (`Ctrl+Space` in VS Code).

The schema describes the fields of the newest DataProduct resource. It doesn't know the rules that span
several fields, so run `product-check` as well before you publish.

## Check files

From a source checkout:

```bash
PUBLISHER_PREFLIGHT_ENABLED=true go run ./cmd/product-check \
  --file website/public/examples/harbour-product.yaml
```

The command is default-off. Set `PUBLISHER_PREFLIGHT_ENABLED=true` explicitly.
For more than one file, repeat `--file`; this is useful when producers and their
consumer are stored separately.

## Check files on a Mac without Go

On a Mac with Apple Silicon, download the checker with a small example. Your Mac needs no Go
and no cluster. The first three commands download it and check that the file is intact:

```bash
curl -fLO https://github.com/devantler-tech/khoist/releases/latest/download/khoist-product-check-darwin-arm64.tar.gz
curl -fLO https://github.com/devantler-tech/khoist/releases/latest/download/khoist-product-check-darwin-arm64.tar.gz.sha256
shasum -a 256 --check khoist-product-check-darwin-arm64.tar.gz.sha256
tar -xzf khoist-product-check-darwin-arm64.tar.gz
PUBLISHER_PREFLIGHT_ENABLED=true ./khoist-product-check/product-check --file khoist-product-check/harbour-product.yaml
```

Expect `OK` behind the file name, then `Validated 1 product(s)`. Now change a value in the example,
or name your own file. A mistake is shown with its line and field.
To uninstall, delete the `khoist-product-check` folder and the two downloaded files.

## Check files on Linux without Go

Choose a [KHoist release](https://github.com/devantler-tech/khoist/releases) that
lists the standalone Linux checker and checksum for your architecture. These
commands use the latest release on amd64. On arm64, replace `amd64` with `arm64`
in each command. To use a specific release, replace `/latest/download/` with
`/download/<tag>/` and substitute its tag. You need Bash, curl, tar, gzip and
sha256sum.

```bash
curl -fLO https://github.com/devantler-tech/khoist/releases/latest/download/khoist-product-check-linux-amd64.tar.gz
curl -fLO https://github.com/devantler-tech/khoist/releases/latest/download/khoist-product-check-linux-amd64.tar.gz.sha256
sha256sum --check khoist-product-check-linux-amd64.tar.gz.sha256
tar -xzf khoist-product-check-linux-amd64.tar.gz
PUBLISHER_PREFLIGHT_ENABLED=true ./khoist-product-check/product-check --file khoist-product-check/harbour-product.yaml
```

Expect `OK` behind the archive name, then `Validated 1 product(s)`. Name your own
declaration with `--file`. To uninstall, delete the `khoist-product-check` folder
and the two downloaded files.

## Check a composition

The repository includes three products: two producers and a consumer with named inputs.

```bash
PUBLISHER_PREFLIGHT_ENABLED=true go run ./cmd/product-check \
  --file docs/examples/composition.yaml
```

Expect three validated products and a required operational feature of `composition`.
The report tells the operator what is needed. It does not enable that feature.

## Use a report

Add `--format json` for a machine-readable report. A valid report does not establish
current readiness, credentials, endpoint access or a complete deployment.
Keep the command's exit status with its output; partial or failed output is not a pass.

The [publisher reference](https://github.com/devantler-tech/khoist/blob/main/docs/publisher-preflight.md)
documents exit codes, bounds, namespace handling and the independent browser report viewer.
The released image also contains `/product-check`; use a verified digest and the
documented read-only container invocation when you do not want to build from source.
