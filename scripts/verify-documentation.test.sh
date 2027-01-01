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
link=''
asset=''
copy_button=''
harbour_command='kubectl apply -f https://khoist.devantler.tech/examples/harbour-product.yaml'
case "$url" in
  https://khoist.devantler.tech/) heading='Data products on Kubernetes' ;;
  https://khoist.devantler.tech/start/installation/)
    heading='Install the controller'
    copy_button="<button title=\"Copy to clipboard\" data-code=\"$harbour_command\"><div></div></button>"
    ;;
  https://khoist.devantler.tech/start/quickstart/) heading='Try a data product' ;;
  https://khoist.devantler.tech/guides/consume-a-product/) heading='Consume a product' ;;
  https://khoist.devantler.tech/start/registry-demo/)
    heading='Explore the registry'
    link='<a href="/start/quickstart/">Run the local quickstart</a>'
    ;;
  https://khoist.devantler.tech/schemas/dataproduct-v1alpha1.json) heading=''; asset=$SCHEMA ;;
  https://khoist.devantler.tech/examples/harbour-product.yaml) heading=''; asset=$EXAMPLE ;;
  *) exit 90 ;;
esac
if [[ $url == https://khoist.devantler.tech/ ]]; then
  link='<a href="/start/quickstart/">Try a data product</a>'
fi
page="<!doctype html><title>$heading | KHoist</title><h1 id=\"_top\">
  $heading </h1>"
if (($(wc -l <"$CALLS") <= FAILURES)) && [[ $url == *"$ONLY" ]]; then
  case "$OUTCOME" in
    dns) printf 000 && exit 6 ;;
    tls) printf 000 && exit 60 ;;
    refused) printf 000 && exit 7 ;;
    missing) printf '%s' "$page" >"$output" && printf 404 && exit 0 ;;
    parked) printf '<title>%s</title><h1>This domain is for sale</h1>%s' "$heading" "$link" >"$output" && printf 200 && exit 0 ;;
    empty) : >"$output" && printf 200 && exit 0 ;;
    missing-harbour-command) printf '%s' "$page" >"$output" && printf 200 && exit 0 ;;
    wrong-harbour-command)
      printf '%s\n' "$page" \
        '<button title="Copy to clipboard" data-code="kubectl apply -f https://khoist.devantler.tech/examples/harbour-observations.yaml"><div></div></button>' >"$output"
      printf 200 && exit 0
      ;;
    harbour-command-decoys)
      printf '%s\n' "$page" \
        "<span data-code=\"$harbour_command\"></span>" \
        "<button data-code=\"$harbour_command.bak\"><div></div></button>" >"$output"
      printf 200 && exit 0
      ;;
    missing-link)
      printf '%s\n' "$page" \
        '<span href="/start/quickstart/">Quickstart</span>' \
        '<a href="/start/installation/" data-href="/start/quickstart/">Install the controller</a>' >"$output"
      printf 200 && exit 0
      ;;
    wrong-schema) printf '%s\n' '{"type":"string"}' >"$output" && printf 200 && exit 0 ;;
    stale-example) sed 's/name: harbour/name: obsolete-harbour/' "$EXAMPLE" >"$output" && printf 200 && exit 0 ;;
  esac
fi
if [[ -n $asset ]]; then
  cat "$asset" >"$output"
else
  printf '%s%s%s' "$page" "$link" "$copy_button" >"$output"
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
		EXAMPLE="$here/../website/public/examples/harbour-product.yaml" \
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
demo=${home}start/registry-demo/
schema=${home}schemas/dataproduct-v1alpha1.json
example=${home}examples/harbour-product.yaml
check 0 "OK $example: Harbour example" 7 none 0 /
check 1 "FAILED $example: response: HTTP status 404 (tried 3 times)" 9 missing 99 /harbour-product.yaml
check 1 "FAILED $example: content: the Harbour example differs from the checked-out file (tried 3 times)" 9 stale-example 99 /harbour-product.yaml
check 1 "FAILED $example: content: the Harbour example differs from the checked-out file (tried 3 times)" 9 parked 99 /harbour-product.yaml
check 0 "OK $example: Harbour example" 8 stale-example 7 /harbour-product.yaml
check 2 'DOCS_ATTEMPTS must be a positive decimal integer' 0 dns 99 / 0
check 2 'DOCS_ATTEMPTS must be a positive decimal integer' 0 none 0 / 1+2
check 2 'DOCS_ATTEMPTS must be a positive decimal integer' 0 none 0 / 18446744073709551617
check 2 'DOCS_DELAY must be a non-negative decimal number of seconds' 0 none 0 / 3 soon
check 2 'DOCS_DELAY must be a non-negative decimal number of seconds' 0 none 0 / 3 -0.5
check 0 "OK $demo: Explore the registry" 7 none 0 /
check 1 "FAILED $home: DNS: the name can't be resolved (tried 8 times)" 42 dns 99 / 08 .0
check 0 "OK $schema: DataProduct editor schema" 7 none 0 / '' ''
check 0 "OK $schema: DataProduct editor schema" 7 none 0 /
check 0 "OK $guide: Install the controller" 7 none 0 /
check 0 "OK $quickstart: Try a data product" 7 none 0 /
check 0 "OK $consumer: Consume a product" 7 none 0 /
check 0 "OK $home: Data products on Kubernetes" 9 dns 2 /
check 1 "FAILED $home: DNS: " 17 dns 99 /
check 1 "FAILED $home: TLS: curl error 60" 17 tls 99 /
check 1 "FAILED $home: connection: curl error 7" 17 refused 99 /
check 1 "FAILED $home: response: HTTP status 404" 17 missing 99 /
check 1 'content: the page has no heading "Data products on Kubernetes"' 17 parked 99 /
check 1 "FAILED $home: content: " 17 empty 99 /
# The homepage needs a quickstart anchor even when the destination works.
check 1 "FAILED $home: content: the page has no link to \"/start/quickstart/\" (tried 3 times)" 9 missing-link 99 "$home"
check 1 "OK $quickstart: Try a data product" 9 missing-link 99 "$home"
# A broken guide is found next to a working homepage, and the report names it.
check 1 "OK $home: Data products on Kubernetes" 9 missing 99 /installation/
check 1 "FAILED $guide: response: HTTP status 404 (tried 3 times)" 9 missing 99 /installation/
check 1 "FAILED $guide: content: the page has no copyable Harbour command (tried 3 times)" 9 missing-harbour-command 99 /installation/
check 1 "FAILED $guide: content: the page has no copyable Harbour command (tried 3 times)" 9 wrong-harbour-command 99 /installation/
check 1 "FAILED $guide: content: the page has no copyable Harbour command (tried 3 times)" 9 harbour-command-decoys 99 /installation/
check 0 "OK $guide: Install the controller" 8 wrong-harbour-command 2 /installation/
# Both a missing quickstart and a quickstart with the wrong heading fail verification.
check 1 "FAILED $quickstart: response: HTTP status 404 (tried 3 times)" 9 missing 99 /quickstart/
check 1 "FAILED $quickstart: content: the page has no heading \"Try a data product\" (tried 3 times)" 9 parked 99 /quickstart/
# A missing consumer guide or a page with the wrong heading fails verification.
check 1 "OK $guide: Install the controller" 9 missing 99 /consume-a-product/
check 1 "FAILED $consumer: response: HTTP status 404 (tried 3 times)" 9 missing 99 /consume-a-product/
check 1 'content: the page has no heading "Consume a product"' 9 parked 99 /consume-a-product/
# The registry demo needs its heading and a quickstart anchor.
check 1 "FAILED $demo: content: the page has no heading \"Explore the registry\" (tried 3 times)" 9 parked 99 /registry-demo/
check 1 "FAILED $demo: content: the page has no link to \"/start/quickstart/\" (tried 3 times)" 9 missing-link 99 /registry-demo/
# The schema can be missing, wrong or still rolling out when all guides work.
check 1 "FAILED $schema: response: HTTP status 404 (tried 3 times)" 9 missing 99 /dataproduct-v1alpha1.json
check 1 "FAILED $schema: content: the schema differs from the checked-out file (tried 3 times)" 9 wrong-schema 99 /dataproduct-v1alpha1.json
check 1 "FAILED $schema: content: the schema differs from the checked-out file (tried 3 times)" 9 parked 99 /dataproduct-v1alpha1.json
check 0 "OK $schema: DataProduct editor schema" 8 wrong-schema 6 /dataproduct-v1alpha1.json
echo "documentation check: the published guides, demo, schema and example handle success, rollout delay and failure"
