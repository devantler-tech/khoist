#!/usr/bin/env bash
# Exercise all native packaging and retry paths without running a Go build.
set -euo pipefail

root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd -P)
work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
mkdir "$work/stubs"

KHOIST_PACKAGE_TEST_TAR=$(command -v tar)
KHOIST_PACKAGE_TEST_SHASUM=$(command -v shasum)
KHOIST_PACKAGE_TEST_MV=$(command -v mv)
KHOIST_PACKAGE_TEST_BINARY="$work/fake-product-check"
KHOIST_PACKAGE_TEST_GO_LOG="$work/go.log"
export KHOIST_PACKAGE_TEST_TAR KHOIST_PACKAGE_TEST_SHASUM KHOIST_PACKAGE_TEST_MV KHOIST_PACKAGE_TEST_BINARY
export KHOIST_PACKAGE_TEST_GO_LOG
printf '#!/bin/sh\necho packaged-product-check\n' >"$KHOIST_PACKAGE_TEST_BINARY"
chmod +x "$KHOIST_PACKAGE_TEST_BINARY"

cat >"$work/stubs/go" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >>"$KHOIST_PACKAGE_TEST_GO_LOG"
case "$*" in
'env GOOS') printf '%s\n' "$KHOIST_PACKAGE_TEST_GOOS"; exit ;;
'env GOARCH') printf '%s\n' "$KHOIST_PACKAGE_TEST_GOARCH"; exit ;;
esac
[[ $1 == build && ${!#} == ./cmd/product-check ]] || exit 90
if [[ $KHOIST_PACKAGE_TEST_FAILURE == build ]]; then
	exit 42
fi
while [[ $# -ge 2 && $1 != -o ]]; do
	shift
done
[[ $# -ge 2 ]] || exit 91
target=$2
cp -- "$KHOIST_PACKAGE_TEST_BINARY" "$target"
chmod +x "$target"
SH

cat >"$work/stubs/tar" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
if [[ $KHOIST_PACKAGE_TEST_FAILURE == archive ]]; then
	[[ $1 == -czf ]] || exit 92
	printf 'partial archive\n' >"$2"
	exit 43
fi
exec "$KHOIST_PACKAGE_TEST_TAR" "$@"
SH

cat >"$work/stubs/shasum" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
[[ $KHOIST_PACKAGE_TEST_GOOS == darwin && $# == 3 && $1 == -a && $2 == 256 ]] || exit 94
if [[ $KHOIST_PACKAGE_TEST_FAILURE == checksum ]]; then
	printf 'partial checksum\n'
	exit 44
fi
exec "$KHOIST_PACKAGE_TEST_SHASUM" "$@"
SH

cat >"$work/stubs/sha256sum" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
[[ ($KHOIST_PACKAGE_TEST_GOOS == linux || $KHOIST_PACKAGE_TEST_GOOS == windows) && $# == 1 ]] || exit 95
if [[ $KHOIST_PACKAGE_TEST_FAILURE == checksum ]]; then
	printf 'partial checksum\n'
	exit 44
fi
exec "$KHOIST_PACKAGE_TEST_SHASUM" -a 256 "$@"
SH

cat >"$work/stubs/mv" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
if [[ $KHOIST_PACKAGE_TEST_FAILURE == publish ]]; then
	[[ $# == 4 && $1 == -- ]] || exit 93
	"$KHOIST_PACKAGE_TEST_MV" -- "$2" "$4"
	exit 45
fi
exec "$KHOIST_PACKAGE_TEST_MV" "$@"
SH

chmod +x "$work/stubs/"*
export PATH="$work/stubs:$PATH"
cd -- "$work"

fail() {
	printf 'package-product-check: %s\n%s\n' "$1" "$output" >&2
	exit 1
}

run() {
	local stage=$1 expected=$2 destination=$3 platform=$4 status=0
	output=$(KHOIST_PACKAGE_TEST_FAILURE="$stage" \
		KHOIST_PACKAGE_TEST_GOOS="${platform%-*}" KHOIST_PACKAGE_TEST_GOARCH="${platform#*-}" \
		bash "$root/scripts/package-product-check.sh" "$destination" 2>&1) || status=$?
	[[ $status == "$expected" ]] || fail "$stage at '$destination' exited $status, expected $expected"
}

name=khoist-product-check
for platform in darwin-amd64 darwin-arm64 linux-amd64 linux-arm64 windows-amd64 windows-arm64; do
	binary=product-check
	if [[ $platform == windows-* ]]; then
		binary=product-check.exe
	fi
	expected_entries=$(printf '%s\n' "$name/" "$name/LICENSE" "$name/harbour-product.yaml" "$name/$binary")
	destination="package output $platform"
	run build 42 "$destination" "$platform"
	[[ ! -e $destination && ! -L $destination ]] || fail 'build failure left the destination behind'
	run archive 43 "$destination" "$platform"
	[[ ! -e $destination && ! -L $destination ]] || fail 'archive failure left the destination behind'
	run checksum 44 "$destination" "$platform"
	[[ ! -e $destination && ! -L $destination ]] || fail 'checksum failure left the destination behind'
	run publish 45 "$destination" "$platform"
	[[ ! -e $destination && ! -L $destination ]] || fail 'partial publication left the destination behind'
	run success 0 "$destination" "$platform"

	archive=$name-$platform.tar.gz
	[[ -s $destination/$archive && -s $destination/$archive.sha256 ]] || fail 'archive and checksum must both be present'
	checksum=$(cd -- "$destination" && "$KHOIST_PACKAGE_TEST_SHASUM" -a 256 "$archive")
	[[ $(cat -- "$destination/$archive.sha256") == "$checksum" ]] || fail 'checksum does not match the archive'
	entries=$("$KHOIST_PACKAGE_TEST_TAR" -tzf "$destination/$archive" | LC_ALL=C sort)
	[[ $entries == "$expected_entries" ]] || fail 'the archive has unexpected contents'
	mkdir "$work/$platform"
	"$KHOIST_PACKAGE_TEST_TAR" -xzf "$destination/$archive" -C "$work/$platform"
	unpacked="$work/$platform/$name"
	[[ -x $unpacked/$binary ]] || fail 'the packaged checker must be executable'
	cmp "$KHOIST_PACKAGE_TEST_BINARY" "$unpacked/$binary" || fail 'the checker does not match the build'
	cmp "$root/website/public/examples/harbour-product.yaml" "$unpacked/harbour-product.yaml" || fail 'the packaged example changed'
	cmp "$root/LICENSE" "$unpacked/LICENSE" || fail 'the packaged license changed'

	existing="existing output $platform"
	mkdir -- "$existing"
	printf 'caller-owned file\n' >"$existing/$archive"
	run denied 2 "$existing" "$platform"
	[[ $(cat -- "$existing/$archive") == 'caller-owned file' && ! -e $existing/$archive.sha256 ]] ||
		fail 'packaging changed an existing destination'
	printf 'PASS: %s packaging retries and preserves an existing destination\n' "$platform"
done

run unsupported 1 'unsupported output' linux-386
[[ ! -e 'unsupported output' && ! -L 'unsupported output' ]] || fail 'unsupported platform left a destination behind'
run unsupported 1 'unsupported Windows output' windows-386
[[ ! -e 'unsupported Windows output' && ! -L 'unsupported Windows output' ]] || fail 'unsupported Windows platform left a destination behind'

check_option() {
	local script=$1 option=$2 expected=$3 status=0
	local stdout="$work/stdout" stderr="$work/stderr"
	local usage=$stdout empty=$stderr
	local label="$script $option"
	if [[ $expected != 0 ]]; then
		usage=$stderr
		empty=$stdout
	fi

	: >"$KHOIST_PACKAGE_TEST_GO_LOG"
	KHOIST_PACKAGE_TEST_FAILURE=success KHOIST_PACKAGE_TEST_GOOS=linux KHOIST_PACKAGE_TEST_GOARCH=amd64 \
		bash "$root/scripts/$script" "$option" >"$stdout" 2>"$stderr" || status=$?
	output=$(cat -- "$stdout" "$stderr")

	[[ ! -e $option && ! -L $option ]] || fail "$label created an output path"
	[[ ! -s $KHOIST_PACKAGE_TEST_GO_LOG ]] || fail "$label invoked Go"
	[[ $status == "$expected" ]] || fail "$label exited $status, expected $expected"
	[[ ! -s $empty ]] || fail "$label wrote to ${empty##*/}"
	[[ $(<"$usage") == *"Usage:"*"$script"* ]] || fail "$label did not print usage on ${usage##*/}"
}

for script in package-product-check.sh package-quickstart.sh; do
	check_option "$script" -h 0
	check_option "$script" --help 0
	check_option "$script" --unknown-option 2
	printf 'PASS: %s handles help and rejects unknown options\n' "$script"
done
