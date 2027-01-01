#!/usr/bin/env bash
# Check that a reader can open the published guides and download the DataProduct editor schema.
# Verify the homepage, guides and registry demo by heading, check the installation command
# and the demo's quickstart link, and compare the schema and Harbour example with their checked-out files.
# Discovery mode checks the published search metadata for the first-use guides.
#
#   verify-documentation.sh [--discovery] [<address>]
#
# The headings come from the page sources in website/src/content/docs. DOCS_ATTEMPTS and
# DOCS_DELAY set how often and how many seconds apart an endpoint is tried while GitHub Pages
# rolls out a deployment.
set -euo pipefail

discovery=false
if [[ ${1-} == --discovery ]]; then
	discovery=true
	shift
fi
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
example_path=/examples/harbour-product.yaml
harbour_command="kubectl apply -f https://khoist.devantler.tech$example_path"
body=$(mktemp)
trap 'rm -f "$body"' EXIT

# Say why the response can't be used, or nothing when it can.
fetch_problem() {
	local url=$1 status=0 code
	shift
	code=$(curl "$@" --silent --max-time 20 --output "$body" --write-out '%{http_code}' -- "$url") || status=$?
	case "$status" in
	0) ;;
	6) echo "DNS: the name can't be resolved" && return ;;
	35 | 51 | 53 | 54 | 58 | 59 | 60 | 66 | 77 | 80 | 82 | 83 | 90 | 91) echo "TLS: curl error $status" && return ;;
	*) echo "connection: curl error $status" && return ;;
	esac
	if [[ $code != 200 ]]; then
		echo "response: HTTP status $code"
	fi
}

# The Astro generator emits plain loc elements inside sitemap and url elements.
# Match those pairs so a comment or a secondary link cannot stand in for the canonical entry.
sitemap_locations() {
	local root=$1 element=$2 xml root_pattern
	xml=$(tr '\n\r\t' '   ' <"$body" | sed -E 's/<!--([^-]|-[^-])*-->//g')
	root_pattern="^[[:space:]]*(<\\?xml[^?]*\\?>[[:space:]]*)?<$root([[:space:]][^>]*)?>.*</$root>[[:space:]]*$"
	[[ $xml =~ $root_pattern ]] || return 1
	printf '%s\n' "$xml" |
		grep -oE "<$element>[[:space:]]*<loc>[[:space:]]*[^<]+</loc>" |
		sed -E 's@^.*<loc>[[:space:]]*@@; s@[[:space:]]*</loc>$@@'
}

discovery_problem() {
	local path=$1 locations expected url
	case "$path" in
	/robots.txt)
		locations=$(awk 'tolower($0) ~ /^[[:space:]]*sitemap[[:space:]]*:/ {
			sub(/^[^:]*:[[:space:]]*/, ""); sub(/[[:space:]]*(#.*)?$/, ""); print
		}' "$body")
		expected=(/sitemap-index.xml)
		;;
	/sitemap-index.xml)
		locations=$(sitemap_locations sitemapindex sitemap) || true
		expected=(/sitemap-0.xml)
		;;
	/sitemap-0.xml)
		locations=$(sitemap_locations urlset url) || true
		expected=(/start/installation/ /start/quickstart/ /guides/consume-a-product/)
		;;
	esac
	while IFS= read -r url; do
		if [[ -n $url && $url != "$address/"* ]]; then
			echo 'content: a sitemap or page URL is outside the configured documentation origin'
			return
		fi
	done <<<"$locations"
	for path in "${expected[@]}"; do
		if ! grep -Fx -- "$address$path" <<<"$locations" >/dev/null; then
			echo "content: missing canonical URL $address$path"
			return
		fi
	done
}

has_harbour_command() {
	# Starlight puts the exact copyable command in the code block's copy button.
	tr '\n\t\r' '   ' <"$body" |
		sed -E 's/<!--([^-]|-[^-])*-->//g' |
		grep -Eo '<button[[:space:]][^>]*>' |
		grep -F -e " data-code=\"$harbour_command\"" -e " data-code='$harbour_command'" >/dev/null
}

problem() {
	local url=$1 heading=$2 link=$3 reason
	if "$discovery"; then
		# Fetch only the known endpoints, without following server redirects or remote URLs.
		reason=$(fetch_problem "$url" --disable --globoff)
		if [[ -n $reason ]]; then
			echo "$reason"
		else
			discovery_problem "${url#"$address"}"
		fi
		return
	fi
	reason=$(fetch_problem "$url" --location)
	if [[ -n $reason ]]; then
		echo "$reason"
	elif [[ $url == "$address$schema_path" || $url == "$address$example_path" ]]; then
		cmp -s "$body" "$website/public${url#"$address"}" || echo "content: the ${heading:-schema} differs from the checked-out file"
	elif ! tr '\n' ' ' <"$body" | grep -Eo '<h1[^>]*>[^<]*</h1>' | sed 's/<[^>]*>//g; s/^ *//; s/ *$//' | grep -Fx -- "$heading" >/dev/null; then
		echo "content: the page has no heading \"$heading\""
	elif [[ -n $link ]] && ! tr '\n\t\r' '   ' <"$body" | grep -Eo '<a[[:space:]][^>]*>' | grep -F -e " href=\"$link\"" -e " href='$link'" >/dev/null; then
		echo "content: the page has no link to \"$link\""
	elif [[ $url == "$address/start/installation/" ]] && ! has_harbour_command; then
		echo "content: the page has no copyable Harbour command"
	fi
}

verify_endpoint() {
	local url=$1 label=$2 heading=${3-} link=${4-} attempt reason
	for ((attempt = 1; ; attempt++)); do
		reason=$(problem "$url" "$heading" "$link")
		if [[ -z $reason ]]; then
			echo "OK $url: $label"
			return
		fi
		if ((attempt >= attempts)); then
			echo "FAILED $url: $reason (tried $attempts times)" >&2
			return 1
		fi
		sleep "$delay"
	done
}

if "$discovery"; then
	for path in /robots.txt /sitemap-index.xml /sitemap-0.xml; do
		verify_endpoint "$address$path" 'search discovery metadata' || exit 1
	done
	exit 0
fi

failed=0
for endpoint in \
	"/ index.mdx /start/quickstart/" \
	"/start/installation/ start/installation.md" \
	"/start/quickstart/ start/quickstart.md" \
	"/guides/consume-a-product/ guides/consume-a-product.md" \
	"/start/registry-demo/ start/registry-demo.mdx /start/quickstart/" \
	"$schema_path" \
	"$example_path"; do
	read -r path source link <<<"$endpoint"
	heading=
	if [[ -n $source ]]; then
		heading=$(sed -n 's/^title: *//p' "$docs/$source" | head -n 1)
		[[ -n $heading ]] || {
			echo "No title in $source" >&2
			exit 2
		}
	elif [[ $path == "$example_path" ]]; then
		heading='Harbour example'
	fi
	verify_endpoint "$address$path" "${heading:-DataProduct editor schema}" "$heading" "$link" || failed=1
done
exit "$failed"
