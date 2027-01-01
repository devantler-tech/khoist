#!/usr/bin/env bash
# Build the product-check download for the current Apple Silicon Mac.
set -euo pipefail

if [[ $# != 1 || -e $1 || -L $1 ]]; then
	echo 'Usage: package-product-check.sh <new output directory>' >&2
	exit 2
fi

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
output=$1
if [[ $output != /* ]]; then
	output=$PWD/$output
fi
cd "$root"

if [[ $(go env GOOS)/$(go env GOARCH) != darwin/arm64 ]]; then
	echo 'Build the product-check download on an Apple Silicon Mac.' >&2
	exit 1
fi

name=khoist-product-check
archive=$name-darwin-arm64.tar.gz
work=$(mktemp -d)
output_created=false
cleanup() {
	local status=$? file
	if [[ $status != 0 && $output_created == true ]]; then
		for file in "$archive" "$archive.sha256"; do
			if [[ -f $output/$file ]]; then
				rm -- "$output/$file"
			fi
		done
		rmdir -- "$output"
	fi
	rm -r -- "$work"
}
trap cleanup EXIT

mkdir "$work/$name"
CGO_ENABLED=0 go build -trimpath -o "$work/$name/" ./cmd/product-check
install -m 0644 website/public/examples/harbour-product.yaml LICENSE "$work/$name/"

tar -czf "$work/$archive" -C "$work" "$name"
(cd "$work" && shasum -a 256 "$archive" >"$archive.sha256")

# Claim the destination only after both files are ready. A competing run
# or an existing directory makes mkdir fail before anything is copied.
mkdir -- "$output"
output_created=true
mv -- "$work/$archive" "$work/$archive.sha256" "$output/"
