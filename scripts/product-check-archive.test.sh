#!/usr/bin/env bash
# Try the product-check download with the commands from the guide, then with a wrong declaration.
# It runs with the Bash 3.2 of macOS.
set -euo pipefail

usage() {
	echo 'Usage: product-check-archive.test.sh <directory with the archive> [darwin-amd64|darwin-arm64|linux-amd64|linux-arm64]' >&2
	exit 2
}

[[ $# -ge 1 && $# -le 2 && -d $1 ]] || usage

platform=${2:-darwin-arm64}
case "$platform" in
darwin-amd64 | darwin-arm64) heading='## Check files on a Mac without Go' ;;
linux-amd64 | linux-arm64) heading='## Check files on Linux without Go' ;;
*) usage ;;
esac

fail() {
	printf 'product-check download: %s\n' "$*" >&2
	exit 1
}

guide=$(cd -- "$(dirname -- "$0")/.." && pwd)/website/src/content/docs/guides/check-declarations.md
PRODUCT_CHECK_ARTIFACTS=$(cd -- "$1" && pwd)
PRODUCT_CHECK_ARCHIVE=khoist-product-check-$platform.tar.gz
PRODUCT_CHECK_RELEASE_TAG=v0.0.0-ci
export PRODUCT_CHECK_ARTIFACTS PRODUCT_CHECK_ARCHIVE PRODUCT_CHECK_RELEASE_TAG

work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
mkdir "$work/stubs" "$work/reader"
awk -v heading="$heading" -v platform="$platform" '
	/^## / { section = $0 }
	/^```bash$/ { code = 1; next }
	/^```$/ { code = 0 }
	code && NF && section == heading {
		if (platform == "linux-arm64") gsub(/linux-amd64/, platform)
		print
	}
' "$guide" >"$work/reader.sh"
[[ -s $work/reader.sh ]] || fail 'the guide is missing its Bash install block'

cat >"$work/stubs/go" <<'SH'
#!/usr/bin/env bash
echo 'The download must not invoke Go.' >&2
exit 1
SH
# Give the reader the tested archive. Otherwise a pull request could pass with the last release.
cat >"$work/stubs/curl" <<'SH'
#!/usr/bin/env bash
release=https://github.com/devantler-tech/khoist/releases/download/$PRODUCT_CHECK_RELEASE_TAG/
archive_url=$release$PRODUCT_CHECK_ARCHIVE
[[ $# == 2 && $1 == -fLO && ($2 == "$archive_url" || $2 == "$archive_url.sha256") ]] || { echo 'unexpected download' >&2; exit 1; }
exec cp -- "$PRODUCT_CHECK_ARTIFACTS/${2#"$release"}" .
SH
chmod +x "$work/stubs/go" "$work/stubs/curl"
export PATH="$work/stubs:$PATH"

cd "$work/reader"
printf '%s\n' "$PRODUCT_CHECK_RELEASE_TAG" | bash -eu "$work/reader.sh" | tee "$work/output"
[[ -f $PRODUCT_CHECK_ARCHIVE && -f $PRODUCT_CHECK_ARCHIVE.sha256 ]] || fail 'the guide did not download both release files'
grep -F 'Validated 1 product(s)' "$work/output" >/dev/null || fail 'the example was not validated'

checker=khoist-product-check/product-check
sed 's/protocol: OpenAPI/protocol: smoke signals/' khoist-product-check/harbour-product.yaml >wrong.yaml
cmp -s khoist-product-check/harbour-product.yaml wrong.yaml && fail 'the wrong declaration equals the example'
code=0
PUBLISHER_PREFLIGHT_ENABLED=true "$checker" --file wrong.yaml >"$work/wrong" 2>&1 || code=$?
[[ $code == 1 ]] || fail "a wrong declaration ended with $code instead of 1"
grep -F 'protocol' "$work/wrong" >/dev/null || fail 'the finding does not name the wrong field'

code=0
"$checker" --file khoist-product-check/harbour-product.yaml >/dev/null 2>&1 || code=$?
[[ $code != 0 ]] || fail 'the checker ran without its explicit switch'
