#!/bin/sh
set -eu
repo_root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
chart="$repo_root/charts/data-product-controller"
render() {
	helm template controller "$chart" --namespace data-product-system --set route.enabled=true --set route.host=catalog.example "$@"
}

assert_unchanged() {
	rendered=$(render "$@")
	if [ "$rendered" != "$base" ]; then
		printf 'Retired UI settings changed rendered resources (%s)\n' "$*" >&2
		exit 1
	fi
}

# All legacy inputs must reproduce this render. Check its resources once.
base=$(render)
deployments=$(printf '%s' "$base" | yq ea -o=json -I=0 'select(.kind == "Deployment")' -)
printf '%s' "$deployments" | jq -s -e '
	length > 0 and all(.[]; all(.spec.template.spec.containers[]; all((.env // [])[];
		.name != "UI_CONTRACT_ENABLED" and .name != "UI_APPEARANCE_ENABLED" and .name != "UI_HOST_ORIGINS"
	)))
' >/dev/null
products=$(printf '%s' "$base" | yq ea -o=json -I=0 'select(.kind == "DataProduct")' -)
printf '%s' "$products" | jq -s -e 'length > 0 and all(.[]; .spec | has("ui") | not)' >/dev/null

for contract in false true invalid; do
	for appearance in false true invalid; do
		assert_unchanged --set uiContract.enabled="$contract" --set uiAppearance.enabled="$appearance"
	done
done
for origin in 'https://kit.example:8443' 'http://kit.example' 'https://*.example' 'https://kit.example/' 'https://127.1'; do
	assert_unchanged --set uiContract.enabled=true --set uiAppearance.enabled=true --set-string "uiContract.additionalHostOrigins[0]=$origin"
done

yq -o=json '.' "$chart/values.yaml" | jq -e 'has("uiContract") == false and has("uiAppearance") == false' >/dev/null
jq -e '.properties | has("uiContract") == false and has("uiAppearance") == false' "$chart/values.schema.json" >/dev/null
printf '%s\n' 'Retired UI chart settings are absent and cannot activate runtime behavior'
