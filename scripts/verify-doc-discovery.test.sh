#!/usr/bin/env bash
# Exercise discovery against the Astro sitemap shape without reaching the network.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
test_dir=$(mktemp -d)
trap 'rm -rf "$test_dir"' EXIT
mkdir "$test_dir/bin"

cat >"$test_dir/bin/curl" <<'BASH'
#!/usr/bin/env bash
set -euo pipefail

url='' output='' follow=false
while (($#)); do
	case "$1" in
		--output | -o) output=$2 && shift 2 ;;
		--write-out | -w | --max-time | --connect-timeout | --proto | --proto-redir | --max-redirs) shift 2 ;;
		--location | --location-trusted | -L* | -[!-]*L*) follow=true && shift ;;
		-*) shift ;;
		*) url=$1 && shift ;;
	esac
done
printf '%s\n' "${url:-'(no URL)'}" >>"$CALLS"
[[ -n $output ]] || exit 90

case "$url" in
	"$ORIGIN/robots.txt")
		sitemap_origin=$ORIGIN
		if [[ $OUTCOME == off-origin-robots ]]; then sitemap_origin=$ORIGIN.outside.example; fi
		printf 'User-agent: *\nAllow: /\nSitemap: %s/sitemap-index.xml\n' "$sitemap_origin" >"$output"
		;;
	"$ORIGIN/sitemap-index.xml")
		if [[ $OUTCOME == redirect ]]; then
			if [[ $follow == true ]]; then
				printf '%s\n' "$ORIGIN/redirected-sitemap.xml" >>"$CALLS"
			else
				printf 'Redirecting to /redirected-sitemap.xml\n' >"$output"
				printf 302
				exit 0
			fi
		fi
		child_origin=$ORIGIN
		if [[ $OUTCOME == off-origin-child ]]; then child_origin=$ORIGIN:8443; fi
		printf '%s%s%s%s\n' '<?xml version="1.0" encoding="UTF-8"?>' \
			'<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><sitemap><loc>' \
			"$child_origin/sitemap-0.xml" '</loc></sitemap></sitemapindex>' >"$output"
		;;
	"$ORIGIN/sitemap-0.xml")
		if [[ $OUTCOME == retry && $(grep -Fxc -- "$url" "$CALLS") == 1 ]]; then
			printf 'Sitemap temporarily unavailable\n' >"$output"
			printf 503
			exit 0
		fi
		{
			printf '%s%s' '<?xml version="1.0" encoding="UTF-8"?>' '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">'
			printf '<url><loc>%s/start/installation/</loc></url>' "$ORIGIN"
			if [[ $OUTCOME == missing-entry ]]; then
				printf '<url><loc>%s/start/quickstart</loc></url>' "$ORIGIN"
				printf '<!-- <url><loc>%s/start/quickstart/</loc></url> -->' "$ORIGIN"
			else
				printf '<url><loc>%s/start/quickstart/</loc></url>' "$ORIGIN"
			fi
			printf '<url><loc>%s/guides/consume-a-product/</loc></url></urlset>\n' "$ORIGIN"
		} >"$output"
		;;
	*) exit 90 ;;
esac
printf 200
BASH
chmod +x "$test_dir/bin/curl"

# check <scenario> <address or empty for default> <attempts> <exit> <failed path> <reason excerpt> <request paths>...
check() {
	local outcome=$1 address=$2 attempts=$3 expected_status=$4 failed_path=$5 excerpt=$6
	local status=0 output origin path
	shift 6
	origin=${address%/}
	origin=${origin:-https://khoist.devantler.tech}
	local args=(--discovery)
	if [[ -n $address ]]; then args+=("$address"); fi
	: >"$test_dir/calls"
	: >"$test_dir/expected-calls"
	for path in "$@"; do
		printf '%s%s\n' "$origin" "$path" >>"$test_dir/expected-calls"
	done
	output=$(PATH="$test_dir/bin:$PATH" CALLS="$test_dir/calls" ORIGIN="$origin" OUTCOME="$outcome" \
		DOCS_ATTEMPTS="$attempts" DOCS_DELAY=0 bash "$here/verify-documentation.sh" "${args[@]}" 2>&1) || status=$?
	if [[ $status != "$expected_status" ||
		($expected_status != 0 && ($output != *"FAILED $origin$failed_path"* || $output != *"$excerpt"*)) ]]; then
		printf 'FAIL %s (exit %s, wanted %s)\n' "$outcome" "$status" "$expected_status" >&2
		if [[ -n $failed_path ]]; then
			printf 'Expected failure at %s containing %q\n' "$origin$failed_path" "$excerpt" >&2
		fi
		printf '%s\n' "$output" >&2
		diff -u "$test_dir/expected-calls" "$test_dir/calls" >&2 || true
		exit 1
	fi
	diff -u "$test_dir/expected-calls" "$test_dir/calls" || {
		printf 'FAIL %s: unexpected requests\n%s\n' "$outcome" "$output" >&2
		exit 1
	}
	printf 'PASS %s\n' "$outcome"
}

address=https://docs.example.test/
check configured-origin "$address" 1 0 '' '' /robots.txt /sitemap-index.xml /sitemap-0.xml
check default-origin '' 1 0 '' '' /robots.txt /sitemap-index.xml /sitemap-0.xml
check missing-entry "$address" 1 1 /sitemap-0.xml "missing canonical URL ${address}start/quickstart/" \
	/robots.txt /sitemap-index.xml /sitemap-0.xml
check off-origin-robots "$address" 1 1 /robots.txt 'outside the configured documentation origin' /robots.txt
check off-origin-child "$address" 1 1 /sitemap-index.xml 'outside the configured documentation origin' \
	/robots.txt /sitemap-index.xml
check redirect "$address" 1 1 /sitemap-index.xml 'HTTP status 302' /robots.txt /sitemap-index.xml
check retry "$address" 2 0 '' '' /robots.txt /sitemap-index.xml /sitemap-0.xml /sitemap-0.xml
