#!/usr/bin/env bash
set -euo pipefail

scripts=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
work=$(mktemp -d)
cleanup() {
	if [[ -n ${listener_pid:-} ]]; then
		kill "$listener_pid" 2>/dev/null || true
		wait "$listener_pid" || true
	fi
	rm -r -- "$work"
}
trap cleanup EXIT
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
case "$*" in
'env GOOS') printf 'linux\n' ;;
'env GOARCH') printf 'amd64\n' ;;
*) exit 66 ;;
esac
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
cat >"$work/stubs/mktemp" <<'SH'
#!/usr/bin/env bash
touch "$QUICKSTART_TEST_WORK/mktemp"
exec "$QUICKSTART_TEST_MKTEMP" "$@"
SH
chmod +x "$work/stubs/"*
QUICKSTART_TEST_MKTEMP=$(command -v mktemp)
test_go=$(command -v go)
export QUICKSTART_TEST_MKTEMP
export PATH="$work/stubs:$PATH" TMPDIR="$work/tmp" QUICKSTART_TEST_WORK="$work"
export QUICKSTART_TEST_PLATFORM='Linux x86_64'
unset KHOIST_QUICKSTART_REGISTRY_PORT
cd "$work"

fail() {
	printf 'FAIL: %s\n%s\n' "$1" "$output" >&2
	exit 1
}

run() {
	local expected=$1 status=0
	shift
	rm -f -- "$work/go" "$work/curl" "$work/mktemp"
	output=$(bash "$@" 2>&1) || status=$?
	[[ $status == "$expected" ]] || fail "exit $status, expected $expected"
}

run_prebuilt() {
	local expected=$1
	shift
	run "$expected" "$bundle/quickstart.sh" "$@"
	[[ ! -e $work/go ]] || fail 'launcher invoked Go'
}

reject() {
	local status=$1 message=$2
	shift 2
	run_prebuilt "$status" "$@"
	[[ $output == *"$message"* && ! -e $work/curl ]] || fail "expected preflight rejection for $message"
}

reject_registry_port() {
	run 2 "$@"
	[[ $output == *KHOIST_QUICKSTART_REGISTRY_PORT* && $output == *65535* ]] ||
		fail 'expected a registry port diagnostic'
	[[ ! -e $work/go && ! -e $work/curl && ! -e $work/mktemp ]] ||
		fail 'invalid registry port triggered Go, a download or temporary work'
}

expect_download() {
	local arch=$1
	if [[ ! -f $work/curl ]] || ! grep -Fxq "https://dl.k8s.io/release/v1.35.0/bin/linux/$arch/kube-apiserver" "$work/curl"; then
		fail "expected the kube-apiserver download for $arch"
	fi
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

mkdir -- "$work/no-checksum"
for tool in bash install mktemp realpath rm touch; do
	ln -s -- "$(command -v "$tool")" "$work/no-checksum/$tool"
done
for tool in curl go uname; do
	ln -s -- "$work/stubs/$tool" "$work/no-checksum/$tool"
done
PATH="$work/no-checksum" reject 1 'requires sha256sum' --prebuilt

for arch in amd64 arm64; do
	case $arch in
	amd64) QUICKSTART_TEST_PLATFORM='Linux x86_64' ;;
	arm64) QUICKSTART_TEST_PLATFORM='Linux aarch64' ;;
	esac
	run_prebuilt 67 --prebuilt
	expect_download "$arch"
done

run 1 "$scripts/quickstart.sh"
[[ $output == *'checkout root'* && ! -e $work/go && ! -e $work/curl ]] ||
	fail 'expected checkout root rejection before invoking Go or downloading'

cd "${scripts%/*}"
PATH="$work/no-checksum" run 1 "$scripts/quickstart.sh"
[[ $output == *'requires sha256sum'* && ! -e $work/mktemp && ! -e $work/curl ]] ||
	fail 'expected a checksum diagnostic before temporary work or downloading'

run 67 "$scripts/quickstart.sh"
expect_download amd64

for port in '' 0 00000 65536 00065536 18446744073709551617 -1 +1 0x80 1.5 ' 1234' '1234 ' $'1234\n'; do
	KHOIST_QUICKSTART_REGISTRY_PORT="$port" reject_registry_port "$scripts/quickstart.sh"
	KHOIST_QUICKSTART_REGISTRY_PORT="$port" reject_registry_port "$bundle/quickstart.sh" --prebuilt
done

QUICKSTART_TEST_PLATFORM='Linux x86_64'
for port in 1 65535 00008; do
	KHOIST_QUICKSTART_REGISTRY_PORT="$port" run 67 "$scripts/quickstart.sh"
	expect_download amd64
	KHOIST_QUICKSTART_REGISTRY_PORT="$port" run_prebuilt 67 --prebuilt
	expect_download amd64
done

"$test_go" build -o "$work/listener" "$scripts/testdata/loopback-listener.go"
"$work/listener" 127.0.0.1:0 "$work/listener.port" &
listener_pid=$!
for ((i = 0; i < 100; i++)); do
	[[ -s $work/listener.port ]] && break
	kill -0 "$listener_pid" || fail 'the existing listener exited before binding'
	sleep 0.02
done
[[ -s $work/listener.port ]] || fail 'the existing listener did not bind'
port=$(<"$work/listener.port")

# Mock downloads and the local Kubernetes API, while the registry attempts a real bind.
cat >"$work/stubs/curl" <<'SH'
#!/usr/bin/env bash
if [[ ${*: -2:1} == -o ]]; then
	output=${*: -1}
	if [[ $output == */kubectl ]]; then
		cp "$QUICKSTART_TEST_WORK/kubectl" "$output"
	else
		: >"$output"
	fi
else
	touch "$QUICKSTART_TEST_WORK/registry-query"
	exit 1
fi
SH
cat >"$work/stubs/tar" <<'SH'
#!/usr/bin/env bash
while (($#)); do
	if [[ $1 == -C ]]; then
		: >"$2/etcd"
		exit 0
	fi
	shift
done
exit 2
SH
cat >"$work/stubs/sha256sum" <<'SH'
#!/usr/bin/env bash
[[ $* == --check ]]
SH
cat >"$bundle/bin/quickstart" <<'SH'
#!/usr/bin/env bash
mkdir state
printf 'https://127.0.0.1:1\n' >state/url
trap 'exit 0' TERM
while true; do sleep 0.05; done
SH
cat >"$bundle/bin/product-check" <<'SH'
#!/usr/bin/env bash
exit 0
SH
cat >"$bundle/bin/khoist" <<'SH'
#!/usr/bin/env bash
while [[ ${1:-} != --registry-bind-address ]]; do shift || exit 2; done
exec "$QUICKSTART_TEST_WORK/listener" "$2" "$QUICKSTART_TEST_WORK/controller.port"
SH
# The downloaded kubectl waits for the controller's actual bind attempt. A failed
# bind prevents the controller from making Harbour ready.
cat >"$work/kubectl" <<'SH'
#!/usr/bin/env bash
if [[ $* == *--for=condition=Ready* ]]; then
	for ((i = 0; i < 100; i++)); do
		[[ ! -f $QUICKSTART_TEST_WORK/controller.port.failed ]] || exit 1
		sleep 0.02
	done
	exit 2
fi
SH
chmod +x "$work/stubs/tar" "$work/stubs/sha256sum"

KHOIST_QUICKSTART_REGISTRY_PORT="$port" run_prebuilt 1 --prebuilt
[[ $output == *'address already in use'* && -f $work/controller.port.failed ]] ||
	fail 'expected the registry bind error from the controller'
[[ $output != *'Published products/harbour-observations'* && ! -e $work/registry-query ]] ||
	fail 'attempted to use the occupied port as the Harbour registry'
kill -0 "$listener_pid" || fail 'the quickstart stopped the existing listener'
(: </dev/tcp/127.0.0.1/"$port") ||
	fail 'the quickstart stopped the existing listener'
[[ -z $(ls -A -- "$TMPDIR") ]] || fail 'the occupied port left temporary files behind'

quickstart_doc="${scripts%/*}/website/src/content/docs/start/quickstart.md"
if grep -q 'KHOIST_QUICKSTART_REGISTRY_PORT' "$quickstart_doc"; then
	doc_release=$(sed -n 's/^[[:space:]]*release=\(v[0-9][0-9.]*\)$/\1/p' "$quickstart_doc")
	[[ -n $doc_release ]] || fail 'missing pinned quickstart release in quickstart.md'
	[[ $doc_release != v12.2.1 ]] ||
		fail 'quickstart.md still pins v12.2.1 while advertising KHOIST_QUICKSTART_REGISTRY_PORT'
	[[ $doc_release =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] ||
		fail "unexpected quickstart release tag: $doc_release"
	major=${BASH_REMATCH[1]}
	minor=${BASH_REMATCH[2]}
	patch=${BASH_REMATCH[3]}
	if ((major < 12 || (major == 12 && minor < 2) || (major == 12 && minor == 2 && patch < 2))); then
		fail "quickstart.md pins $doc_release, which predates KHOIST_QUICKSTART_REGISTRY_PORT (v12.2.2)"
	fi
	check_line=$(grep -nE "^[[:space:]]*sha256sum --check \"\\\$archive\\.sha256\"[[:space:]]*$" "$quickstart_doc" | head -n1 | cut -d: -f1)
	extract_line=$(grep -nE "^[[:space:]]*tar -xzf \"\\\$archive\"[[:space:]]*$" "$quickstart_doc" | head -n1 | cut -d: -f1)
	[[ -n $check_line && -n $extract_line && $check_line -lt $extract_line ]] ||
		fail 'quickstart.md must verify archive checksum before extracting'
fi

# Exercise the launcher's query loop with an offline consumer fixture.
# Use a colon in the demo path to check Go's certificate-directory delimiter.
query_dir="$work/demo:trust"
mkdir -p -- "$query_dir/state" "$work/caller-certs"
printf 'demo CA\n' >"$query_dir/state/ca.crt"
printf 'caller CA\n' >"$work/caller-ca.crt"
printf 'extra CA\n' >"$work/caller-certs/extra.crt"
printf '{}\n' >"$query_dir/descriptor.json"
cat >"$query_dir/api-consumer" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
if [[ ${SSL_CERT_FILE-} != "$dir/state/ca.crt" || ! -s $SSL_CERT_FILE ]]; then
	echo 'api-consumer must use the generated CA file' >&2
	exit 1
fi
if [[ ${SSL_CERT_DIR-} == *:* ]]; then
	echo 'api-consumer must receive a single certificate directory' >&2
	exit 1
fi
if [[ $PWD != "$dir" || ${SSL_CERT_DIR-} == /* || ! -d ${SSL_CERT_DIR-} || -n $(ls -A -- "$SSL_CERT_DIR") ]]; then
	echo 'api-consumer must use an empty demo certificate directory' >&2
	exit 1
fi
[[ $# == 8 && $1 == --descriptor && $2 == "$dir/descriptor.json" &&
	$3 == --output && $4 == observations && $5 == --approved-endpoint &&
	$6 == "$base/api/observations" && $7 == --station ]]
printf 'queried %s\n' "$8"
SH
chmod +x "$query_dir/api-consumer"
{
	cat <<'SH'
set -euo pipefail
caller_dir=$PWD
SH
	sed -n '/^query() /,$p' "$bundle/quickstart.sh"
	cat <<'SH'
[[ $PWD == "$caller_dir" ]] || { echo 'query changed the caller directory' >&2; exit 1; }
[[ $SSL_CERT_FILE == "$QUICKSTART_TEST_WORK/caller-ca.crt" &&
	$SSL_CERT_DIR == "$QUICKSTART_TEST_WORK/caller-certs" ]] ||
	{ echo 'query changed the caller certificate settings' >&2; exit 1; }
SH
} >"$work/query.sh"
SSL_CERT_FILE="$work/caller-ca.crt" SSL_CERT_DIR="$work/caller-certs" \
	dir="$query_dir" base=https://127.0.0.1:18080 registry=127.0.0.1:18982 \
	run 0 "$work/query.sh" <<<'refshaleoen'
[[ $output == *$'queried nordhavn\nqueried refshaleoen' ]] || fail 'expected both demo queries'

[[ -z $(ls -A -- "$TMPDIR") ]] || fail 'left temporary files behind'
echo 'PASS: quickstart preflight and query trust'
