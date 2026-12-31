#!/usr/bin/env bash
# The network is the external boundary, so a stand-in for curl plays each outcome.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
test_dir=$(mktemp -d)
trap 'rm -rf "$test_dir"' EXIT
mkdir "$test_dir/bin"

# Every call appends its address to the log. The first FAILURES calls play OUTCOME; the rest succeed.
cat >"$test_dir/bin/curl" <<'BASH'
#!/usr/bin/env bash
set -euo pipefail
while (($#)); do
  case "$1" in
    --output) output=$2 && shift 2 ;;
    --max-time | --write-out) shift 2 ;;
    --*) shift ;;
    *) url=$1 && shift ;;
  esac
done
echo "$url" >>"$CALLS"
case "$url" in
  https://khoist.devantler.tech/) heading='Data products on Kubernetes' ;;
  https://khoist.devantler.tech/start/installation/) heading='Install the controller' ;;
  https://khoist.devantler.tech/start/quickstart/) heading='Try a data product' ;;
  https://khoist.devantler.tech/guides/consume-a-product/) heading='Consume a product' ;;
  https://khoist.devantler.tech/schemas/dataproduct-v1alpha1.json) heading='' ;;
  *) exit 90 ;;
esac
page="<!doctype html><title>$heading | KHoist</title><h1 id=\"_top\">
  $heading </h1>"
if (($(wc -l <"$CALLS") <= FAILURES)) && [[ $url == *"$ONLY" ]]; then
  case "$OUTCOME" in
    dns) printf 000 && exit 6 ;;
    tls) printf 000 && exit 60 ;;
    refused) printf 000 && exit 7 ;;
    missing) printf '%s' "$page" >"$output" && printf 404 && exit 0 ;;
    parked) printf '<title>%s</title><h1>This domain is for sale</h1>' "$heading" >"$output" && printf 200 && exit 0 ;;
    empty) : >"$output" && printf 200 && exit 0 ;;
    wrong-schema) printf '%s\n' '{"type":"string"}' >"$output" && printf 200 && exit 0 ;;
  esac
fi
if [[ -n $heading ]]; then
  printf '%s' "$page" >"$output"
else
  cat "$SCHEMA" >"$output"
fi
printf 200
BASH
chmod +x "$test_dir/bin/curl"

# check <expected exit> <expected text> <expected calls> <outcome> <failures> <address ending> [attempts] [delay]
check() {
	local status=0 output
	: >"$test_dir/calls"
	output=$(PATH="$test_dir/bin:$PATH" CALLS="$test_dir/calls" OUTCOME=$4 FAILURES=$5 ONLY=$6 \
		SCHEMA="$here/../website/public/schemas/dataproduct-v1alpha1.json" \
		DOCS_ATTEMPTS=${7-3} DOCS_DELAY=${8-0} bash "$here/verify-documentation.sh" 2>&1) || status=$?
	if [[ $status != "$1" || $output != *"$2"* || $(wc -l <"$test_dir/calls") -ne $3 ]]; then
		printf 'case %s: exit %s, %s calls\n%s\n' "$4" "$status" "$(wc -l <"$test_dir/calls")" "$output" >&2
		exit 1
	fi
}

home=https://khoist.devantler.tech/
guide=${home}start/installation/
quickstart=${home}start/quickstart/
consumer=${home}guides/consume-a-product/
schema=${home}schemas/dataproduct-v1alpha1.json
check 2 'DOCS_ATTEMPTS must be a positive decimal integer' 0 dns 99 / 0
check 2 'DOCS_ATTEMPTS must be a positive decimal integer' 0 none 0 / 1+2
check 2 'DOCS_ATTEMPTS must be a positive decimal integer' 0 none 0 / 18446744073709551617
check 2 'DOCS_DELAY must be a non-negative decimal number of seconds' 0 none 0 / 3 soon
check 2 'DOCS_DELAY must be a non-negative decimal number of seconds' 0 none 0 / 3 -0.5
check 1 "FAILED $home: DNS: the name can't be resolved (tried 8 times)" 33 dns 99 / 08 .0
check 0 "OK $schema: DataProduct editor schema" 5 none 0 / '' ''
check 0 "OK $schema: DataProduct editor schema" 5 none 0 /
check 0 "OK $guide: Install the controller" 5 none 0 /
check 0 "OK $quickstart: Try a data product" 5 none 0 /
check 0 "OK $consumer: Consume a product" 5 none 0 /
check 0 "OK $home: Data products on Kubernetes" 7 dns 2 /
check 1 "FAILED $home: DNS: " 13 dns 99 /
check 1 "FAILED $home: TLS: curl error 60" 13 tls 99 /
check 1 "FAILED $home: connection: curl error 7" 13 refused 99 /
check 1 "FAILED $home: response: HTTP status 404" 13 missing 99 /
check 1 'content: the page has no heading "Data products on Kubernetes"' 13 parked 99 /
check 1 "FAILED $home: content: " 13 empty 99 /
# A broken guide is found next to a working homepage, and the report names it.
check 1 "OK $home: Data products on Kubernetes" 7 missing 99 /installation/
check 1 "FAILED $guide: response: HTTP status 404 (tried 3 times)" 7 missing 99 /installation/
# Both a missing quickstart and a quickstart with the wrong heading fail verification.
check 1 "FAILED $quickstart: response: HTTP status 404 (tried 3 times)" 7 missing 99 /quickstart/
check 1 "FAILED $quickstart: content: the page has no heading \"Try a data product\" (tried 3 times)" 7 parked 99 /quickstart/
# A missing consumer guide or a page with the wrong heading fails verification.
check 1 "OK $guide: Install the controller" 7 missing 99 /consume-a-product/
check 1 "FAILED $consumer: response: HTTP status 404 (tried 3 times)" 7 missing 99 /consume-a-product/
check 1 'content: the page has no heading "Consume a product"' 7 parked 99 /consume-a-product/
# The schema can be missing, wrong or still rolling out when all guides work.
check 1 "FAILED $schema: response: HTTP status 404 (tried 3 times)" 7 missing 99 /dataproduct-v1alpha1.json
check 1 "FAILED $schema: content: the schema differs from the checked-out file (tried 3 times)" 7 wrong-schema 99 /dataproduct-v1alpha1.json
check 1 "FAILED $schema: content: the schema differs from the checked-out file (tried 3 times)" 7 parked 99 /dataproduct-v1alpha1.json
check 0 "OK $schema: DataProduct editor schema" 6 wrong-schema 5 /dataproduct-v1alpha1.json
echo "documentation check: the published guides and schema handle success, rollout delay and failure"
