#!/usr/bin/env bash
# Verify installed runtime absence and the delivered rejection of new legacy UI.
: "${repo_root:?run through tests/source/run.sh}"
: "${test_dir:?integration scratch directory is required}"

kube get deployment dpc -o json | jq -e 'all(.spec.template.spec.containers[]; all((.env // [])[]; (.name != "UI_CONTRACT_ENABLED" and .name != "UI_APPEARANCE_ENABLED" and .name != "UI_HOST_ORIGINS")))' >/dev/null
probe --url http://dpc/assets/ui-contract.js --want-status 404
probe --url http://dpc/api/v1/ui-config --want-status 404
probe --url http://dpc/api/v1/workspace-config --contains '"discoveryEnabled":false,"lineageEnabled":false'
echo 'PASS: installed controller exposes no presentation runtime or operator grants'

yq -o=json '.' "$repo_root/docs/examples/http-source-product.yaml" |
	jq '.metadata.name="ui-admission-fixture" | .spec.ui={url:"https://product.example/ui",title:"Synthetic interface",
		contract:{apiVersion:"data-product-ui/v2",hostOrigins:["https://catalog.example"],capabilities:["status","resize","appearance"]}}' \
		>"$test_dir/ui-admission.json"
for protocol in v1 v2; do
	jq --arg protocol "$protocol" '.spec.ui.contract.apiVersion="data-product-ui/" + $protocol' \
		"$test_dir/ui-admission.json" >"$test_dir/ui-$protocol.json"
	if kube apply --dry-run=server --validate=strict -f "$test_dir/ui-$protocol.json" >"$test_dir/ui-admission.log" 2>&1; then
		echo 'admission unexpectedly accepted a retired UI declaration' >&2
		exit 1
	fi
	grep -F 'strict decoding error: unknown field "spec.ui"' "$test_dir/ui-admission.log" >/dev/null
done
jq 'del(.spec.ui)' "$test_dir/ui-admission.json" >"$test_dir/ui-free.json"
kube apply --dry-run=server --validate=strict -f "$test_dir/ui-free.json" >/dev/null
echo 'PASS: installed admission rejects the retired field and accepts the same UI-free declaration'
