#!/usr/bin/env bash
# Publish only to our own Kubernetes API server. No nodes or shared kubeconfig.
set -euo pipefail

product_fixture=website/public/examples/harbour-product.yaml
crd_path=config/crd/bases
crd_file=data.devantler.tech_dataproducts.yaml
if (($# == 0)); then
	prebuilt=false
elif (($# == 1)) && [[ $1 == --prebuilt ]]; then
	prebuilt=true
else
	printf 'Usage: %s [--prebuilt]\n' "$0" >&2
	exit 2
fi

registry_port=${KHOIST_QUICKSTART_REGISTRY_PORT-18982}
if [[ $registry_port =~ ^0*([123456789][0123456789]{0,4})$ ]] && ((BASH_REMATCH[1] <= 65535)); then
	registry=127.0.0.1:${BASH_REMATCH[1]}
else
	echo 'KHOIST_QUICKSTART_REGISTRY_PORT must be a decimal port from 1 to 65535.' >&2
	exit 2
fi

if [[ $prebuilt == true ]]; then
	case "$(uname -sm)" in
	'Linux x86_64') platform=linux/amd64 ;;
	'Linux aarch64') platform=linux/arm64 ;;
	*) platform=unsupported ;;
	esac
else
	if [[ ! -f go.mod || ! -f $product_fixture || ! -f $crd_path/$crd_file ]]; then
		echo 'Run bash scripts/quickstart.sh from the KHoist checkout root.' >&2
		exit 1
	fi
	platform="$(go env GOOS)/$(go env GOARCH)"
fi

case "$platform" in
linux/amd64)
	server_sha=999e4874de50139f40929d6a9f4844efc66ad09647dc0e84031daca4711f12b6
	client_sha=a2e984a18a0c063279d692533031c1eff93a262afcc0afdc517375432d060989
	etcd_sha=887afaa4a99f22d802ccdfbe65730a5e79aa5c9ce2c8799c67e9d804c50ecedb
	;;
linux/arm64)
	server_sha=1aed32db5585e85950560f8fdb09f4dfe6e5f3bcf81f0996f24ce4869cfcd7b8
	client_sha=58f82f9fe796c375c5c4b8439850b0f3f4d401a52434052f2df46035a8789e25
	etcd_sha=8a15f5427c111ff4692753682374970fb68878401d946c2c28bdad6857db652f
	;;
darwin/arm64)
	envtest_sha=bb5d0bb3975956331b0aa0c039955b4c4dc6c5c288e5af369364c7d2fbeac11a025227dabb127569080b259dd29b697cc77fa77abd27ae26721ddb23e8ee0613
	;;
*)
	if [[ $prebuilt == true ]]; then
		echo 'Run the publication example on Linux (amd64 or arm64).' >&2
	else
		echo 'Run the source publication example on Linux (amd64 or arm64) or macOS (Apple Silicon).' >&2
	fi
	exit 1
	;;
esac

if [[ $prebuilt == true ]]; then
	launcher=$(realpath -e -- "${BASH_SOURCE[0]}")
	bundle=${launcher%/*}
	binaries=(khoist quickstart api-consumer product-check)
	product_fixture="$bundle/$product_fixture"
	crd_path="$bundle/$crd_path/$crd_file"

	require_bundle_file() {
		local file=$1
		if [[ ! -f $file || ! -r $file || ! -s $file || $(realpath -e -- "$file") != "$file" ]]; then
			printf 'Quickstart bundle requires a readable, nonempty regular file at %s\n' "$file" >&2
			exit 1
		fi
	}
	for name in "${binaries[@]}"; do
		file="$bundle/bin/$name"
		require_bundle_file "$file"
		if [[ ! -x $file ]]; then
			printf 'Quickstart bundle requires an executable file at %s\n' "$file" >&2
			exit 1
		fi
	done
	require_bundle_file "$crd_path"
	require_bundle_file "$product_fixture"
fi

if [[ $platform == darwin/arm64 ]]; then
	checksum=(shasum -a 512 --check)
	checksum_error='The macOS quickstart requires shasum.'
else
	checksum=(sha256sum --check)
	checksum_error='The quickstart requires sha256sum. Install GNU Coreutils and try again.'
fi
if ! command -v "${checksum[0]}" >/dev/null; then
	printf '%s\n' "$checksum_error" >&2
	exit 1
fi

dir=$(mktemp -d)
dir=$(cd "$dir" && pwd)
cleanup() {
	local status=$?
	if [[ -n ${controller:-} ]]; then
		kill "$controller" 2>/dev/null || true
		wait "$controller" || true
		if ((status != 0)); then cat "$dir/controller.log" >&2; fi
	fi
	if [[ -n ${helper:-} ]]; then
		kill "$helper" 2>/dev/null || true
		if ! wait "$helper"; then
			tail -n 100 "$dir/control-plane.log" >&2
			status=1
		fi
	fi
	rm -rf -- "$dir"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

if [[ $prebuilt == true ]]; then
	for name in "${binaries[@]}"; do
		install -m 0700 -- "$bundle/bin/$name" "$dir/$name"
	done
	install -m 0600 -- "$crd_path" "$dir/dataproducts.yaml"
	install -m 0600 -- "$product_fixture" "$dir/harbour-product.yaml"
	crd_path="$dir/dataproducts.yaml"
	product_fixture="$dir/harbour-product.yaml"
fi

download() {
	curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
		--max-time 180 --retry 3 --retry-all-errors "$1" -o "$dir/$2"
	(cd "$dir" && printf '%s  %s\n' "$3" "$2" | "${checksum[@]}")
}

echo 'Downloading and checking the local Kubernetes tools…'
if [[ $platform == darwin/arm64 ]]; then
	download https://github.com/kubernetes-sigs/controller-tools/releases/download/envtest-v1.35.0/envtest-v1.35.0-darwin-arm64.tar.gz \
		envtest.tar.gz "$envtest_sha"
	tar -xzf "$dir/envtest.tar.gz" -C "$dir" --strip-components=2 \
		controller-tools/envtest/kube-apiserver controller-tools/envtest/kubectl controller-tools/envtest/etcd
else
	kubernetes=https://dl.k8s.io/release/v1.35.0/bin/$platform
	download "$kubernetes/kube-apiserver" kube-apiserver "$server_sha"
	download "$kubernetes/kubectl" kubectl "$client_sha"
	archive=etcd-v3.6.6-linux-${platform#linux/}
	download "https://storage.googleapis.com/etcd/v3.6.6/$archive.tar.gz" etcd.tar.gz "$etcd_sha"
	tar -xzf "$dir/etcd.tar.gz" -C "$dir" --strip-components=1 "$archive/etcd"
fi
chmod +x "$dir/kube-apiserver" "$dir/kubectl" "$dir/etcd"

if [[ $prebuilt == false ]]; then
	echo 'Building the controller, demo and consumer…'
	go build -o "$dir/" . ./examples/quickstart ./examples/api-consumer ./cmd/product-check
fi
(
	cd "$dir"
	export KUBEBUILDER_CONTROLPLANE_STOP_TIMEOUT="${KUBEBUILDER_CONTROLPLANE_STOP_TIMEOUT:-75s}"
	export KUBEBUILDER_ATTACH_CONTROL_PLANE_OUTPUT="${KUBEBUILDER_ATTACH_CONTROL_PLANE_OUTPUT:-true}"
	exec ./quickstart
) >"$dir/control-plane.log" 2>&1 &
helper=$!
for ((i = 0; i < 180; i++)); do
	[[ -s $dir/state/url ]] && break
	kill -0 "$helper" || exit 1
	sleep 1
done
if [[ ! -s $dir/state/url ]]; then
	echo 'Timed out waiting for the local API server.' >&2
	exit 1
fi

export KUBECONFIG="$dir/state/config"
base=$(<"$dir/state/url")
sed -e "s|https://api.example.com/observations|$base/api/observations|" \
	-e "s|https://api.example.com/openapi.json|$base/openapi.json|" \
	-e "s|https://products.example.com/harbour|$base/harbour|" \
	"$product_fixture" >"$dir/product.yaml"
PUBLISHER_PREFLIGHT_ENABLED=true "$dir/product-check" --file "$dir/product.yaml"

"$dir/kubectl" apply -f "$crd_path"
"$dir/kubectl" wait --for=condition=Established crd/dataproducts.data.devantler.tech --timeout=60s
REGISTRY_DISCOVERY_ENABLED=true "$dir/khoist" --kubeconfig "$KUBECONFIG" \
	--registry-bind-address "$registry" --metrics-bind-address 0 --health-probe-bind-address 0 \
	>"$dir/controller.log" 2>&1 &
controller=$!
"$dir/kubectl" create namespace products
"$dir/kubectl" apply -f "$dir/product.yaml"
"$dir/kubectl" -n products wait --for=condition=Ready dataproduct/harbour-observations --timeout=60s
kill -0 "$controller"
curl --fail --silent --show-error --max-time 10 --max-filesize 65536 --noproxy '*' \
	"http://$registry/api/v2/products/products/harbour-observations" >"$dir/descriptor.json"

# Use a relative certificate directory because Go splits SSL_CERT_DIR on colons.
query() (
	cd -- "$dir"
	SSL_CERT_FILE="$dir/state/ca.crt" SSL_CERT_DIR=empty-certs \
		exec ./api-consumer --descriptor "$dir/descriptor.json" \
		--output observations --approved-endpoint "$base/api/observations" --station "$1"
)
mkdir -- "$dir/empty-certs"
echo "Published products/harbour-observations. Open http://$registry while this runs."
query nordhavn
while read -r -p 'Station (nordhavn or refshaleoen, Enter to quit): ' station && [[ -n $station ]]; do
	query "$station"
done
