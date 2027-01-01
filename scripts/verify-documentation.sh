#!/usr/bin/env bash
# Check that a reader can open the published guides and download the DataProduct editor schema.
# Verify the homepage, guides and registry demo by heading, check the demo's quickstart link,
# and compare the schema byte for byte with the checked-out public file.
#
#   verify-documentation.sh [<address>]
#
# The headings come from the page sources in website/src/content/docs. DOCS_ATTEMPTS and
# DOCS_DELAY set how often and how many seconds apart an endpoint is tried while GitHub Pages
# rolls out a deployment.
set -euo pipefail

address=${1:-https://khoist.devantler.tech}
address=${address%/}
attempts=${DOCS_ATTEMPTS:-10}
delay=${DOCS_DELAY:-15}
# Strip leading zeroes for decimal arithmetic and reject counts Bash cannot represent.
attempts=${attempts#"${attempts%%[!0]*}"}
if [[ ! $attempts =~ ^[1-9][0-9]*$ ]] || [[ $((attempts)) != "$attempts" ]]; then
	echo 'DOCS_ATTEMPTS must be a positive decimal integer within Bash integer range.' >&2
	exit 2
fi
if [[ ! $delay =~ ^([0-9]+([.][0-9]*)?|[.][0-9]+)$ ]]; then
	echo 'DOCS_DELAY must be a non-negative decimal number of seconds.' >&2
	exit 2
fi
website=$(cd "$(dirname "${BASH_SOURCE[0]}")/../website" && pwd)
docs=$website/src/content/docs
schema_path=/schemas/dataproduct-v1alpha1.json
body=$(mktemp)
trap 'rm -f "$body"' EXIT

# Say why the response can't be used, or nothing when it can. Only HTML responses need a heading.
problem() {
	local url=$1 heading=$2 link=$3 status=0 code
	code=$(curl --silent --location --max-time 20 --output "$body" --write-out '%{http_code}' "$url") || status=$?
	case "$status" in
	0) ;;
	6) echo "DNS: the name can't be resolved" && return ;;
	35 | 51 | 53 | 54 | 58 | 59 | 60 | 66 | 77 | 80 | 82 | 83 | 90 | 91) echo "TLS: curl error $status" && return ;;
	*) echo "connection: curl error $status" && return ;;
	esac
	if [[ $code != 200 ]]; then
		echo "response: HTTP status $code"
	elif [[ -z $heading ]]; then
		cmp -s "$body" "$website/public$schema_path" || echo "content: the schema differs from the checked-out file"
	elif ! tr '\n' ' ' <"$body" | grep -Eo '<h1[^>]*>[^<]*</h1>' | sed 's/<[^>]*>//g; s/^ *//; s/ *$//' | grep -Fx -- "$heading" >/dev/null; then
		echo "content: the page has no heading \"$heading\""
	elif [[ -n $link ]] && ! tr '\n\t\r' '   ' <"$body" | grep -Eo '<a[[:space:]][^>]*>' | grep -F -e " href=\"$link\"" -e " href='$link'" >/dev/null; then
		echo "content: the page has no link to \"$link\""
	fi
}

failed=0
for endpoint in \
	"/ index.mdx" \
	"/start/installation/ start/installation.md" \
	"/start/quickstart/ start/quickstart.md" \
	"/guides/consume-a-product/ guides/consume-a-product.md" \
	"/start/registry-demo/ start/registry-demo.mdx /start/quickstart/" \
	"$schema_path"; do
	read -r path source link <<<"$endpoint"
	heading=
	if [[ -n $source ]]; then
		heading=$(sed -n 's/^title: *//p' "$docs/$source" | head -n 1)
		[[ -n $heading ]] || {
			echo "No title in $source" >&2
			exit 2
		}
	fi
	url=$address$path
	for ((attempt = 1; ; attempt++)); do
		reason=$(problem "$url" "$heading" "$link")
		if [[ -z $reason ]]; then
			echo "OK $url: ${heading:-DataProduct editor schema}"
			break
		fi
		if ((attempt >= attempts)); then
			echo "FAILED $url: $reason (tried $attempts times)" >&2
			failed=1
			break
		fi
		sleep "$delay"
	done
done
exit "$failed"
