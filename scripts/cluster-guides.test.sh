#!/usr/bin/env bash
# Exercise the public first-install and API publication guides on a disposable cluster.
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

read_bash_blocks() {
	local blocks
	blocks=$(awk '
		/^```bash$/ { in_block = 1; next }
		/^```$/ && in_block { printf "%c", 30; in_block = 0; next }
		in_block { print }
		END { if (in_block) exit 1 }
	' "$2") || return 1
	mapfile -d $'\x1e' -t "$1" < <(printf '%s' "$blocks")
}

install=()
publish=()
read_bash_blocks install website/src/content/docs/start/installation.md
read_bash_blocks publish website/src/content/docs/guides/publish-an-api.md

verified_chart_steps=$(
	cat <<'GUIDE'
chart_ref='oci://ghcr.io/devantler-tech/charts/khoist@<verified-chart-digest>'
helm show chart "$chart_ref"
helm template data-product-controller "$chart_ref"
GUIDE
)

if [[ ${#install[@]} != 8 || ${#publish[@]} != 3 ||
	${install[0]} != 'helm install '* || ${install[1]} != 'helm uninstall '* ||
	${install[2]} != kubectl*'port-forward '* || ${install[3]} != 'kubectl create namespace '* ||
	${install[4]} != 'kubectl apply '* || ${install[5]} != kubectl*'delete dataproduct '* ||
	${install[6]} != "$verified_chart_steps "* ||
	${install[7]} != "helm install data-product-controller \"\$chart_ref\" "* ||
	${publish[0]} != 'PUBLISHER_PREFLIGHT_ENABLED=true go run '* ||
	${publish[1]} != 'kubectl apply '* || ${publish[2]} != kubectl*'delete dataproduct '* ]]; then
	echo 'The guide commands changed. Check the sequence and expected results.' >&2
	exit 1
fi
for block in "${install[@]}" "${publish[@]}"; do
	bash -n -c "$block"
done
if [[ $# == 1 && $1 == --check-steps ]]; then
	exit 0
fi
if [[ $# != 0 ]]; then
	echo 'Usage: cluster-guides.test.sh [--check-steps]' >&2
	exit 2
fi

if [[ -z ${KUBECONFIG:-} || ! -f $KUBECONFIG || $(kubectl config current-context) != kind-khoist-guides ]] ||
	! kind get clusters | grep -Fx khoist-guides >/dev/null; then
	echo 'The guide test requires its disposable kind-khoist-guides cluster and an explicit kubeconfig.' >&2
	exit 1
fi
if [[ -e product.yaml || -L product.yaml ]]; then
	echo 'The guide test needs a checkout without a product.yaml.' >&2
	exit 1
fi

run_step() {
	printf '+ %s\n' "$1" >&2
	bash -euc "$1"
}

log=$(mktemp)
forward_pid=''
product_file=''
cleanup() {
	if [[ -n $forward_pid ]]; then
		kill "$forward_pid" 2>/dev/null || true
		wait "$forward_pid" 2>/dev/null || true
	fi
	rm -- "$log"
	if [[ -n $product_file ]]; then
		rm -- "$product_file"
	fi
}
trap cleanup EXIT

wait_for_registry() {
	local filter=$1 attempt response
	for ((attempt = 0; attempt < 30; attempt++)); do
		if ! kill -0 "$forward_pid"; then
			cat "$log" >&2
			return 1
		fi
		if response=$(curl -fsS --max-time 2 http://127.0.0.1:8081/api/v1/products 2>/dev/null) &&
			jq -e "$filter" <<<"$response" >/dev/null; then
			return 0
		fi
		sleep 1
	done
	printf 'The registry did not return the expected products.\n' >&2
	cat "$log" >&2
	return 1
}

run_step "${install[0]}"
printf '+ %s\n' "${install[2]}" >&2
bash -euc "exec ${install[2]}" >"$log" 2>&1 &
forward_pid=$!
wait_for_registry '.products | length == 0'
curl -fsS --max-time 5 http://127.0.0.1:8081/ >/dev/null
run_step "${install[3]}"
run_step "${install[4]}"
product='.products[] | select(.namespace == "products" and .name == "harbour-observations")'
wait_for_registry "any($product; .displayName == \"Harbour observations\")"
run_step "${install[5]}"
wait_for_registry "any($product; true) | not"

# Use reserved domains for the edited declaration. The registry checks metadata.
product_file=product.yaml
sed -e 's/example\.com/harbour.test/g' -e 's/Harbour team/Harbour guide team/' -e 's/v1\.0\.0/v1.0.1/' \
	website/public/examples/harbour-product.yaml >"$product_file"
run_step "${publish[0]}"
run_step "${publish[1]}"
kubectl --namespace products wait --for=condition=Ready dataproduct/harbour-observations --timeout=90s
wait_for_registry "any($product; .ready and .owner.name == \"Harbour guide team\" and .version == \"v1.0.1\" and
  any(.outputs[]; .name == \"observations\" and .url == \"https://api.harbour.test/observations\"))"
run_step "${publish[2]}"
wait_for_registry "any($product; true) | not"
