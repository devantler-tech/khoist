#!/usr/bin/env bash
# Build the product-check download for the current platform.
set -euo pipefail

description='Build the product-check download for amd64 or arm64 on Darwin, Linux or Windows.'
usage() {
	printf '%s\n' 'Usage: package-product-check.sh <new output directory>' "$description"
}

if [[ $# == 1 && ($1 == --help || $1 == -h) ]]; then
	usage
	exit 0
fi
if [[ $# != 1 || $1 == -* || -e $1 || -L $1 ]]; then
	usage >&2
	exit 2
fi

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
output=$1
if [[ $output != /* ]]; then
	output=$PWD/$output
fi
cd "$root"

os=$(go env GOOS)
arch=$(go env GOARCH)
binary=product-check
case "$os/$arch" in
darwin/amd64 | darwin/arm64) checksum=(shasum -a 256) ;;
linux/amd64 | linux/arm64) checksum=(sha256sum) ;;
windows/amd64 | windows/arm64)
	checksum=(sha256sum)
	binary=product-check.exe
	;;
*)
	echo 'Build the product-check download for amd64 or arm64 on Darwin, Linux or Windows.' >&2
	exit 1
	;;
esac

name=khoist-product-check
archive=$name-$os-$arch.tar.gz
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
CGO_ENABLED=0 go build -trimpath -o "$work/$name/$binary" ./cmd/product-check
install -m 0644 website/public/examples/harbour-product.yaml LICENSE "$work/$name/"

tar -czf "$work/$archive" -C "$work" "$name"
(cd "$work" && "${checksum[@]}" "$archive" >"$archive.sha256")

# Claim the destination only after both files are ready. A competing run
# or an existing directory makes mkdir fail before anything is copied.
mkdir -- "$output"
output_created=true
mv -- "$work/$archive" "$work/$archive.sha256" "$output/"
