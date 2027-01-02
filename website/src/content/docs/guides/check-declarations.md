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

## Check files with Homebrew

If you use Homebrew on macOS or Linux with an x86-64 or Arm64 processor,
add the public Devantler Tech tap.

```bash
brew tap devantler-tech/tap
```

Review the [public `khoist` cask definition](https://github.com/devantler-tech/homebrew-tap/blob/main/Casks/khoist.rb)
before trusting it. The trust command allows this individual cask to run its Ruby
code with your user privileges.

```bash
brew trust --cask devantler-tech/tap/khoist
brew install --cask devantler-tech/tap/khoist
```

Save the [example declaration](/examples/harbour-product.yaml) as
`harbour-product.yaml` and run the installed checker from the folder where you saved it.

```bash
PUBLISHER_PREFLIGHT_ENABLED=true khoist-product-check --file harbour-product.yaml
```

Expect `Validated 1 product(s)`. To check your own declaration, pass its local path to `--file`.

## Check declarations in pull requests

Put the [example declaration](/examples/harbour-product.yaml) in your repository
at `products/harbour-product.yaml`, or change the file path below to point to a
declaration you already keep there. Save this job in
`.github/workflows/check-data-products.yaml`:

```yaml
name: Check data products
on: pull_request
permissions:
  contents: read
jobs:
  declarations:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - name: Validate data products
        shell: bash
        env:
          PUBLISHER_PREFLIGHT_ENABLED: 'true'
        run: |
          set -euo pipefail
          release=v12.2.1
          archive=khoist-product-check-linux-amd64.tar.gz
          sha256=ab26d556498bc2146abbf1dbef439abe2da65c576d7145cb84baaa4c485b3fb7
          work=$(mktemp -d "$RUNNER_TEMP/khoist-check.XXXXXX")
          trap 'rm -r -- "$work"' EXIT
          cd "$work"
          curl --fail --silent --show-error --location \
            "https://github.com/devantler-tech/khoist/releases/download/$release/$archive" \
            --output "$archive"
          printf '%s  %s\n' "$sha256" "$archive" | sha256sum --check
          tar -xzf "$archive"
          ./khoist-product-check/product-check --file "$GITHUB_WORKSPACE/products/harbour-product.yaml"
```

The job uses the published Linux amd64 checker from KHoist v12.2.1. It checks the
archive's pinned SHA-256 digest before running the binary. When updating the
checker, update the release tag and the digest from the matching Linux amd64
archive together. The job needs no Go installation, cluster or Kubernetes
credentials. Expect `Validated 1 product(s)` for the example. Invalid declarations
and unresolved dependencies fail the job.
If the declaration names another product as an input, supply that product in the
same file or pass its file with another `--file`.

## Check files on a Mac without Go

Choose a [KHoist release](https://github.com/devantler-tech/khoist/releases) that lists the archive
for your Mac and its matching `.sha256` file. Look for `khoist-product-check-darwin-arm64.tar.gz`
on Apple Silicon or `khoist-product-check-darwin-amd64.tar.gz` on Intel. If no release lists both
files for your Mac, [run the checker from source](#check-files).
Open Bash in an empty folder, paste the whole block and enter the chosen release tag when prompted.

```bash
(
  set -e
  case "$(uname -sm)" in
    'Darwin arm64') architecture=arm64 ;;
    'Darwin x86_64')
      architecture=amd64
      if [ "$(sysctl -in sysctl.proc_translated)" = 1 ]; then
        architecture=arm64
      fi
      ;;
    *)
      printf '%s\n' 'Use a Mac with Apple Silicon or Intel, or run the checker from source with Go.' >&2
      exit 1
      ;;
  esac
  read -r -p 'KHoist release tag: ' release
  archive="khoist-product-check-darwin-${architecture}.tar.gz"
  base="https://github.com/devantler-tech/khoist/releases/download/$release"
  curl -fLO "$base/$archive"
  curl -fLO "$base/$archive.sha256"
  shasum -a 256 --check "$archive.sha256"
  tar -xzf "$archive"
  PUBLISHER_PREFLIGHT_ENABLED=true ./khoist-product-check/product-check --file khoist-product-check/harbour-product.yaml
)
```

Expect `OK` after the archive name, then `Validated 1 product(s)`. Now change a value in the example,
or name your own file. A mistake is shown with its line and field.
To uninstall, delete the `khoist-product-check` folder and the two downloaded files.

## Check files on Linux without Go

On Linux amd64 or arm64, choose a [KHoist release](https://github.com/devantler-tech/khoist/releases)
that lists the standalone checker and its `.sha256` file for your architecture.
Open Bash in an empty folder, paste the whole block and enter the release tag when prompted.
You need curl, tar, gzip and sha256sum.

```bash
(
  set -e
  case "$(uname -sm)" in
    'Linux x86_64') architecture=amd64 ;;
    'Linux aarch64') architecture=arm64 ;;
    *)
      printf '%s\n' 'Use Linux amd64 or arm64, or run the checker from a source checkout with Go.' >&2
      exit 1
      ;;
  esac
  read -r -p 'KHoist release tag: ' release
  archive="khoist-product-check-linux-${architecture}.tar.gz"
  base="https://github.com/devantler-tech/khoist/releases/download/$release"
  curl -fLO "$base/$archive"
  curl -fLO "$base/$archive.sha256"
  sha256sum --check "$archive.sha256"
  tar -xzf "$archive"
  PUBLISHER_PREFLIGHT_ENABLED=true ./khoist-product-check/product-check --file khoist-product-check/harbour-product.yaml
)
```

Expect `OK` after the archive name, then `Validated 1 product(s)`. Name your own
declaration with `--file`. To uninstall, delete the `khoist-product-check` folder
and the two downloaded files.

## Check files on Windows without Go

Choose a [KHoist release](https://github.com/devantler-tech/khoist/releases) that lists the archive
for your Windows architecture and its matching `.sha256` file. Look for
`khoist-product-check-windows-amd64.tar.gz` on Windows x64 or
`khoist-product-check-windows-arm64.tar.gz` on Windows Arm64.
Open PowerShell in an empty folder, paste the first block and enter your architecture
and the chosen release tag when prompted.

```powershell
$archive = & {
    $ErrorActionPreference = 'Stop'
    $architecture = (Read-Host 'Windows architecture (amd64 or arm64)').Trim().ToLowerInvariant()
    if ($architecture -notin 'amd64', 'arm64') {
        throw 'Enter amd64 for Windows x64 or arm64 for Windows Arm64.'
    }
    $tag = Read-Host 'Tag of the chosen KHoist release'
    $archive = "khoist-product-check-windows-$architecture.tar.gz"
    $release = "https://github.com/devantler-tech/khoist/releases/download/$tag"
    Invoke-WebRequest -UseBasicParsing -Uri "$release/$archive" -OutFile $archive
    Invoke-WebRequest -UseBasicParsing -Uri "$release/$archive.sha256" -OutFile "$archive.sha256"
    $archive
}
```

In the same PowerShell window, paste the next block to verify the archive,
unpack it with `tar.exe` and check the bundled declaration.

```powershell
& {
    $ErrorActionPreference = 'Stop'
    $pattern = '^([a-fA-F0-9]{64})[ \t]+\*?' + [regex]::Escape($archive) + '$'
    $checksum = [regex]::Match((Get-Content -LiteralPath "$archive.sha256" -Raw).Trim(), $pattern)
    if (-not $checksum.Success -or (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ne $checksum.Groups[1].Value) {
        throw "SHA-256 verification failed for $archive."
    }
    Write-Output "$($archive): OK"
    tar.exe -xzf $archive
    if ($LASTEXITCODE -ne 0) { throw "Could not unpack $archive." }

    $previousPreflight = $env:PUBLISHER_PREFLIGHT_ENABLED
    try {
        $env:PUBLISHER_PREFLIGHT_ENABLED = 'true'
        .\khoist-product-check\product-check.exe --file .\khoist-product-check\harbour-product.yaml
        if ($LASTEXITCODE -ne 0) { throw 'Declaration check failed.' }
    } finally {
        $env:PUBLISHER_PREFLIGHT_ENABLED = $previousPreflight
    }
}
```

Expect `OK` after the archive name, then `Validated 1 product(s)`. To check your
own declaration, put its path after `--file`. An unsupported `protocol` value
produces a finding for that field and exits with status `1`. To uninstall,
delete the `khoist-product-check` folder and the two downloaded files.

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
