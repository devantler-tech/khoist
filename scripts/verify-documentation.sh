#!/usr/bin/env bash
# Check that a reader can open the published guides: the homepage, the installation guide
# and the consumer guide, each with its own heading, so that a parked domain or an error page
# never passes.
#
#   verify-documentation.sh [<address>]
#
# The headings come from the page sources in website/src/content/docs. DOCS_ATTEMPTS and
# DOCS_DELAY set how often and how many seconds apart a page is tried while GitHub Pages
# rolls out a deployment.
set -euo pipefail

address=${1:-https://khoist.devantler.tech}
address=${address%/}
attempts=${DOCS_ATTEMPTS:-10}
delay=${DOCS_DELAY:-15}
docs=$(cd "$(dirname "${BASH_SOURCE[0]}")/../website/src/content/docs" && pwd)
body=$(mktemp)
trap 'rm -f "$body"' EXIT

# Say why the page can't be used, or nothing when it can.
problem() {
	local url=$1 heading=$2 status=0 code
	code=$(curl --silent --location --max-time 20 --output "$body" --write-out '%{http_code}' "$url") || status=$?
	case "$status" in
	0) ;;
	6) echo "DNS: the name can't be resolved" && return ;;
	35 | 51 | 53 | 54 | 58 | 59 | 60 | 66 | 77 | 80 | 82 | 83 | 90 | 91) echo "TLS: curl error $status" && return ;;
	*) echo "connection: curl error $status" && return ;;
	esac
	if [[ $code != 200 ]]; then
		echo "response: HTTP status $code"
	elif ! tr '\n' ' ' <"$body" | grep -Eo '<h1[^>]*>[^<]*</h1>' | sed 's/<[^>]*>//g; s/^ *//; s/ *$//' | grep -Fx -- "$heading" >/dev/null; then
		echo "content: the page has no heading \"$heading\""
	fi
}

failed=0
for page in "/ index.mdx" "/start/installation/ start/installation.md" "/guides/consume-a-product/ guides/consume-a-product.md"; do
	read -r path source <<<"$page"
	heading=$(sed -n 's/^title: *//p' "$docs/$source" | head -n 1)
	[[ -n $heading ]] || {
		echo "No title in $source" >&2
		exit 2
	}
	url=$address$path
	for ((attempt = 1; ; attempt++)); do
		reason=$(problem "$url" "$heading")
		if [[ -z $reason ]]; then
			echo "OK $url: $heading"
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
