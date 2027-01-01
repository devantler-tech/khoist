#!/usr/bin/env bash
# Use Git Bash for the harness and Windows PowerShell for the guide commands.
set -euo pipefail

fail() {
	printf 'Windows quickstart: %s\n' "$*" >&2
	exit 1
}

guide=website/src/content/docs/start/quickstart.md
work=$(mktemp -d)
demo=

run_powershell() {
	local script
	script=$(cat)
	powershell.exe -NoLogo -NoProfile -NonInteractive -Command "$script"
}

stop_demo() {
	QUICKSTART_DEMO_PID=$demo run_powershell <<'POWERSHELL'
$ErrorActionPreference = 'Stop'
$demo = Get-Process -Id $env:QUICKSTART_DEMO_PID -ErrorAction SilentlyContinue
if ($null -ne $demo) {
    if ($demo.ProcessName -ne 'demo-product') { throw 'The demo process ID was reused.' }
    Stop-Process -InputObject $demo -Force
    if (-not $demo.WaitForExit(5000)) { throw 'The demo did not stop in five seconds.' }
}
POWERSHELL
}

cleanup() {
	local status=$?
	if [[ -n $demo ]] && ! stop_demo; then status=1; fi
	if (( status != 0 )) && [[ -f $work/demo.log ]]; then cat "$work/demo.log" >&2; fi
	rm -rf -- "$work"
	exit "$status"
}
trap cleanup EXIT

awk -v directory="$work" '
	{ sub(/\r$/, "") }
	/^```powershell$/ { block++; code = 1; next }
	/^```$/ { code = 0 }
	code { print > (directory "/block-" block) }
	END { if (block != 3 || code) exit 1 }
' "$guide" || fail 'the PowerShell blocks changed. Check the sequence and expected results.'
mapfile -t all <"$work/block-1"
mapfile -t filtered <"$work/block-2"
[[ ${#all[@]} == 1 && ${#filtered[@]} == 2 && -s $work/block-3 ]] ||
	fail 'the PowerShell blocks changed. Check the sequence and expected results.'

export QUICKSTART_WORK
QUICKSTART_WORK=$(cygpath -aw "$work")
printf '%s\n' 'Building the demo API'
go build -o "$(cygpath -aw "$work/demo-product.exe")" ./cmd/demo-product
if curl.exe --max-time 1 --silent http://127.0.0.1:18080/healthz >/dev/null; then
	fail 'port 18080 is already serving HTTP.'
fi
printf '%s\n' 'Starting the demo API'
# Use a file for the PID so inherited handles cannot keep a command
# substitution waiting for the background process to exit.
run_powershell >"$work/demo.pid" <<'POWERSHELL'
$ErrorActionPreference = 'Stop'
$process = Start-Process -FilePath (Join-Path $env:QUICKSTART_WORK 'demo-product.exe') `
    -ArgumentList '--listen-address', '127.0.0.1:18080' -NoNewWindow -PassThru `
    -RedirectStandardOutput (Join-Path $env:QUICKSTART_WORK 'demo.out') `
    -RedirectStandardError (Join-Path $env:QUICKSTART_WORK 'demo.log')
$process.Id
POWERSHELL
demo=$(<"$work/demo.pid")
demo=${demo%$'\r'}
[[ $demo =~ ^[0-9]+$ ]] || fail 'Windows PowerShell did not report the demo process ID.'
for ((attempt = 0; attempt < 30; attempt++)); do
	if curl.exe --max-time 1 --silent --fail http://127.0.0.1:18080/healthz >/dev/null; then break; fi
	sleep 1
done
(( attempt < 30 )) || fail 'the demo did not become ready at 127.0.0.1:18080.'

run_request() {
	printf '+ %s\n' "$1" >&2
	# Leave the PowerShell variables for the child shell to expand.
	# shellcheck disable=SC2016
	printf '%s\n' "\$ErrorActionPreference = 'Stop'" "$1" 'exit $LASTEXITCODE' | run_powershell
}

run_request "${all[0]}" | jq -e '(.items | map(.station) | sort) == ["nordhavn","refshaleoen"]'
run_request "${filtered[0]}" | jq -e '.items | length == 1 and .[0].station == "nordhavn" and
	.[0].temperatureCelsius == 16.8 and .[0].salinityPsu == 14.2'
run_request "${filtered[1]}" | jq -e '.openapi and .paths["/api/observations"].get'
stop_demo
demo=

# Seed a disabled flag so the guide must both enable and restore it.
printf '%s\n' 'Checking the declaration in Windows PowerShell'
{
	cat <<'POWERSHELL'
$ErrorActionPreference = 'Stop'
$env:PUBLISHER_PREFLIGHT_ENABLED = 'false'
POWERSHELL
	cat "$work/block-3"
	cat <<'POWERSHELL'
if ($env:PUBLISHER_PREFLIGHT_ENABLED -ne 'false') { throw 'The checker flag was not restored.' }
exit $LASTEXITCODE
POWERSHELL
} | run_powershell | grep -F 'Validated 1 product(s)'
