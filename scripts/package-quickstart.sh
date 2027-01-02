#!/usr/bin/env bash
# Build a portable copy of the local publication example for the current Linux architecture.
set -euo pipefail

description='Build the quickstart bundle for Linux amd64 or arm64.'
usage() {
	printf '%s\n' 'Usage: package-quickstart.sh <new output directory>' "$description"
}

if [[ $# == 1 && ( $1 == --help || $1 == -h ) ]]; then
	usage
	exit 0
fi
if [[ $# != 1 || $1 == -* || -e $1 || -L $1 ]]; then
	usage >&2
	exit 2
fi

output=$(realpath -m -- "$1")
root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
cd "$root"

platform=$(go env GOOS GOARCH | paste -sd / -)
case "$platform" in
linux/amd64 | linux/arm64) ;;
*)
	printf '%s\n' "$description" >&2
	exit 1
	;;
esac

work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
bundle=$work/bundle
mkdir -p "$bundle/bin"

CGO_ENABLED=0 go build -trimpath -o "$bundle/bin/" . ./examples/quickstart ./examples/api-consumer ./cmd/product-check
install -m 0755 scripts/quickstart.sh "$bundle/quickstart.sh"
install -m 0644 LICENSE "$bundle/LICENSE"
for path in config/crd/bases/data.devantler.tech_dataproducts.yaml website/public/examples/harbour-product.yaml; do
	install -D -m 0644 "$path" "$bundle/$path"
done

archive=khoist-quickstart-linux-${platform#linux/}.tar.gz
tar -czf "$work/$archive" -C "$bundle" quickstart.sh LICENSE bin config website
(cd "$work" && sha256sum "$archive" >"$archive.sha256")

mkdir -- "$output"
if ! mv -- "$work/$archive" "$work/$archive.sha256" "$output/"; then
	rm -f -- "$output/$archive" "$output/$archive.sha256"
	rmdir -- "$output"
	exit 1
fi
