#!/usr/bin/env bash
set -euo pipefail

scripts=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
bundle="$work/quickstart bundle"
crd="$bundle/config/crd/bases/data.devantler.tech_dataproducts.yaml"
product="$bundle/website/public/examples/harbour-product.yaml"
mkdir -p "$bundle/bin" "${crd%/*}" "${product%/*}" "$work/stubs" "$work/tmp"
cp -- "$scripts/quickstart.sh" "$bundle/quickstart.sh"
printf 'kind: CustomResourceDefinition\n' >"$crd"
printf 'kind: DataProduct\n' >"$product"
for name in khoist quickstart api-consumer product-check; do
	printf '#!/usr/bin/env bash\nexit 99\n' >"$bundle/bin/$name"
	chmod +x "$bundle/bin/$name"
done

cat >"$work/stubs/go" <<'SH'
#!/usr/bin/env bash
touch "$QUICKSTART_TEST_WORK/go"
exit 66
SH
cat >"$work/stubs/uname" <<'SH'
#!/usr/bin/env bash
[[ $* == -sm ]] || exit 66
printf '%s\n' "$QUICKSTART_TEST_PLATFORM"
SH
cat >"$work/stubs/curl" <<'SH'
#!/usr/bin/env bash
printf '%s\n' "$@" >"$QUICKSTART_TEST_WORK/curl"
exit 67
SH
chmod +x "$work/stubs/"*
export PATH="$work/stubs:$PATH" TMPDIR="$work/tmp" QUICKSTART_TEST_WORK="$work"
export QUICKSTART_TEST_PLATFORM='Linux x86_64'
cd "$work"

fail() {
	printf 'FAIL: %s\n%s\n' "$1" "$output" >&2
	exit 1
}

run() {
	local expected=$1 status=0
	shift
	rm -f -- "$work/go" "$work/curl"
	output=$(bash "$bundle/quickstart.sh" "$@" 2>&1) || status=$?
	[[ $status == "$expected" ]] || fail "exit $status, expected $expected"
	[[ ! -e $work/go ]] || fail 'launcher invoked Go'
}

reject() {
	local status=$1 message=$2
	shift 2
	run "$status" "$@"
	[[ $output == *"$message"* && ! -e $work/curl ]] || fail "expected preflight rejection for $message"
}

reject 2 'Usage:' --unknown
reject 2 'Usage:' --prebuilt extra

chmod -x "$bundle/bin/api-consumer"
reject 1 'requires an executable file' --prebuilt
chmod +x "$bundle/bin/api-consumer"

mv -- "$bundle/bin/product-check" "$work/product-check"
reject 1 'bin/product-check' --prebuilt
ln -s -- "$work/product-check" "$bundle/bin/product-check"
reject 1 'bin/product-check' --prebuilt
rm -- "$bundle/bin/product-check"
mv -- "$work/product-check" "$bundle/bin/product-check"

mv -- "$crd" "$work/crd"
reject 1 'data.devantler.tech_dataproducts.yaml' --prebuilt
mv -- "$work/crd" "$crd"
: >"$product"
reject 1 'harbour-product.yaml' --prebuilt
printf 'kind: DataProduct\n' >"$product"

QUICKSTART_TEST_PLATFORM='Darwin arm64' reject 1 'Linux (amd64 or arm64)' --prebuilt

for arch in amd64 arm64; do
	case $arch in
	amd64) QUICKSTART_TEST_PLATFORM='Linux x86_64' ;;
	arm64) QUICKSTART_TEST_PLATFORM='Linux aarch64' ;;
	esac
	run 67 --prebuilt
	grep -Fxq "https://dl.k8s.io/release/v1.35.0/bin/linux/$arch/kube-apiserver" "$work/curl" ||
		fail "wrong upstream tool for $arch"
done

[[ -z $(ls -A -- "$TMPDIR") ]] || fail 'left temporary files behind'
echo 'PASS: prebuilt quickstart preflight'
