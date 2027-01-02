#!/usr/bin/env bash
# Use Git Bash for the harness and Windows PowerShell for the guide commands.
set -euo pipefail

usage() {
	echo 'Usage: product-check-windows-archive.test.sh <directory with the archive> [amd64|arm64]' >&2
	exit 2
}

[[ $# -ge 1 && $# -le 2 && -d $1 ]] || usage

architecture=${2-amd64}
case "$architecture" in
amd64 | arm64) ;;
*) usage ;;
esac

root=$(cd -- "$(dirname -- "$0")/.." && pwd)
guide="$root/website/src/content/docs/guides/check-declarations.md"
archive="khoist-product-check-windows-$architecture.tar.gz"
work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
cp -- "$1/$archive" "$1/$archive.sha256" "$work/"

# Use the artifact from this run. The first block downloads a published release.
awk '
	{ sub(/\r$/, "") }
	/^## / { section = ($0 == "## Check files on Windows without Go") }
	section && /^```powershell$/ { block++; code = 1; next }
	section && /^```$/ { code = 0; next }
	section && code && block == 2 { print }
	END { if (block != 2 || code) exit 1 }
' "$guide" >"$work/steps" && [[ -s $work/steps ]] || {
	echo 'Expected separate download and verification blocks in the Windows guide.' >&2
	exit 1
}

run_powershell() {
	local script
	script=$(cat)
	powershell.exe -NoLogo -NoProfile -NonInteractive -Command "$script"
}

cd -- "$work"
{
	printf "\$archive = '%s'\n" "$archive"
	cat <<'POWERSHELL'
$ErrorActionPreference = 'Stop'
$previousPath = $env:PATH
$previousPreflight = $env:PUBLISHER_PREFLIGHT_ENABLED
try {
    $env:PATH = Join-Path $env:SystemRoot 'System32'
    if (Get-Command go.exe -CommandType Application -ErrorAction SilentlyContinue) {
        throw 'Go is available on the test PATH.'
    }
    $env:PUBLISHER_PREFLIGHT_ENABLED = 'false'
    $valid = & {
POWERSHELL
	cat "$work/steps"
	cat <<'POWERSHELL'
    }
    $valid
    if (-not (($valid -join "`n") -match 'Validated 1 product\(s\)')) { throw 'The packaged example was not validated.' }
    if ($env:PUBLISHER_PREFLIGHT_ENABLED -ne 'false') { throw 'The checker flag was not restored.' }
    if (-not (Test-Path -LiteralPath '.\khoist-product-check\LICENSE' -PathType Leaf)) {
        throw 'The archive is missing its LICENSE file.'
    }

    $checker = '.\khoist-product-check\product-check.exe'
    $example = '.\khoist-product-check\harbour-product.yaml'
    $declaration = Get-Content -LiteralPath $example -Raw
    $wrong = $declaration.Replace('protocol: OpenAPI', 'protocol: smoke signals')
    if ($wrong -ceq $declaration) { throw 'The wrong declaration equals the example.' }
    [System.IO.File]::WriteAllText((Join-Path $PWD.Path 'wrong.yaml'), $wrong)
    $env:PUBLISHER_PREFLIGHT_ENABLED = 'true'
    $finding = & $checker --file '.\wrong.yaml'
    $code = $LASTEXITCODE
    if ($code -ne 1 -or -not (($finding -join "`n") -match 'InvalidField /spec/outputs/0/protocol:')) {
        throw "Expected a protocol finding with exit 1. Got exit ${code}: $finding"
    }

    $env:PUBLISHER_PREFLIGHT_ENABLED = $null
    # Windows PowerShell represents redirected native stderr as an error record.
    $ErrorActionPreference = 'Continue'
    $disabled = & $checker --file $example 2>&1
    $code = $LASTEXITCODE
    $ErrorActionPreference = 'Stop'
    if ($code -ne 1 -or -not (($disabled -join "`n") -match 'publisher preflight is disabled')) {
        throw "Expected the checker to refuse without its opt-in. Got exit ${code}: $disabled"
    }
} finally {
    $env:PATH = $previousPath
    $env:PUBLISHER_PREFLIGHT_ENABLED = $previousPreflight
}
exit 0
POWERSHELL
} | run_powershell
