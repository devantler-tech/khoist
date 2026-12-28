#!/usr/bin/env bash
# Sourced by run.sh inside its owned ephemeral cluster and cleanup boundary.
# Runs the released composing workload against two disposable HTTPS producers.
: "${repo_root:?run through tests/source/run.sh}"
: "${test_dir:?}" "${source_container:?}" "${DPC_SOURCE_IP:?}" "${DPC_FIXTURE_IMAGE:?}"

summary=https://dpc-composed-product.products.svc.cluster.local
# summary_probe calls the composed API from the consumer, which trusts its certificate.
summary_probe() { kube exec summary-consumer -- /fixture probe --timeout 10s "$@"; }
# producers switches the disposable producers between predefined states.
producers() { docker exec "$source_container" /fixture control "products-$1" >/dev/null; }
# summary_ready reads the current readiness, and optionally which berth-status version it used.
summary_ready() {
	kube get dataproduct harbour-summary -o json |
		jq -e --arg reason "$1" --arg status "$2" --arg version "${3:-}" '
    . as $product |
    ($version == "" or any(.status.inputs[]?; .productRef.name == "berth-status" and .version == $version)) and
    any(.status.conditions[]?; .type == "Ready" and .reason == $reason and
      .status == $status and .observedGeneration == $product.metadata.generation)' >/dev/null
}

kube get deployments -l app.kubernetes.io/component=composed-product -o json | jq -e '.items | length == 0' >/dev/null
echo 'PASS: composed product workload absent by default'

mkdir "$test_dir/summary-tls"
openssl req -x509 -newkey rsa:2048 -nodes -sha256 -days 1 -subj /CN=summary \
	-addext "subjectAltName=DNS:${summary#https://}" \
	-keyout "$test_dir/summary-tls/tls.key" -out "$test_dir/summary-tls/tls.crt" >/dev/null 2>&1
kube create secret generic summary-tls --from-file="$test_dir/summary-tls/tls.key" \
	--from-file="$test_dir/summary-tls/tls.crt" >/dev/null
kube create secret generic producer-ca --from-file=ca.crt="$test_dir/tls/tls.crt" >/dev/null
kube create configmap summary-ca --from-file=ca.crt="$test_dir/summary-tls/tls.crt" >/dev/null
# summary-stranger trusts the certificate too, so only the NetworkPolicy can stop it.
for pod in summary-consumer=source-consumer summary-stranger=stranger; do
	name="${pod%%=*}" label="${pod#*=}" yq 'select(.kind == "Pod") | .metadata.name = strenv(name) |
  .metadata.labels.app = strenv(label) |
  .spec.containers[0].image = strenv(DPC_FIXTURE_IMAGE) |
  .spec.volumes = [{"name": "ca", "configMap": {"name": "summary-ca"}}] |
  .spec.containers[0].volumeMounts = [{"name": "ca", "mountPath": "/ca", "readOnly": true}] |
  .spec.containers[0].env = [{"name": "SSL_CERT_FILE", "value": "/ca/ca.crt"}]' \
		"$repo_root/tests/source/consumer.yaml" | kube apply -f - >/dev/null
done
kube --request-timeout=0 wait pod/summary-consumer pod/summary-stranger --for=condition=Ready --timeout=120s

jq -n --arg cidr "$DPC_SOURCE_IP/32" '{composition:{enabled:true},composedProduct:{enabled:true,
  rowsURL:"https://source.products.svc.cluster.local/rows",exportURL:"https://source.products.svc.cluster.local/visitors",
  producerEgress:[{to:[{ipBlock:{cidr:$cidr}}],ports:[{port:443,protocol:"TCP"}]}],
  producerCASecretName:"producer-ca",tlsSecretName:"summary-tls",consumerPodLabels:{app:"source-consumer"}}}' \
	>"$test_dir/composed-values.yaml"
install_chart --values "$test_dir/composed-values.yaml"
kube apply -f "$repo_root/docs/examples/composed-product.yaml"
wait_for 'composed product accepts both inputs' 120 summary_ready DependenciesReady True
wait_for 'consumer reads both inputs in one answer' 60 summary_probe --url "$summary/api/summary" \
	--contains '{"rows":[{"id":"quay","value":"open"}],"export":{"visitors":12}}'
summary_probe --url "$summary/openapi.json" --contains '"openapi":"3.1.0"'
summary_probe --url "$summary/healthz"
kube exec summary-stranger -- /fixture probe --timeout 3s --url "$summary/healthz" --want-error
echo 'PASS: only the named consumer reaches the composed product'

producers compatible
kube patch dataproduct berth-status --type=merge -p '{"spec":{"version":"v1.1.0"}}'
summary_probe --url "$summary/api/summary" --contains '{"rows":[{"id":"quay","value":"open"}],"export"'
wait_for 'compatible producer upgrade keeps the composed product ready' 120 summary_ready DependenciesReady True v1.1.0
echo 'PASS: compatible producer upgrade changes neither the answer nor the contract'

producers breaking
kube patch dataproduct berth-status --type=merge -p '{"spec":{"version":"v2.0.0"}}'
summary_probe --url "$summary/api/summary" --want-status 503 --contains 'a producer is unavailable'
wait_for 'breaking producer upgrade makes the composed product incompatible' 120 summary_ready ContractIncompatible False v2.0.0

kube patch dataproduct berth-status --type=merge -p '{"spec":{"version":"v1.1.0"}}'
producers down
summary_probe --url "$summary/api/summary" --want-status 503 --contains 'a producer is unavailable'
echo 'PASS: one unavailable producer gives an error, never partial data'
producers healthy
summary_probe --url "$summary/api/summary" --contains '"export":{"visitors":12}'
wait_for 'composed product recovers with its producers' 120 summary_ready DependenciesReady True

kube delete -f "$repo_root/docs/examples/composed-product.yaml"
kube delete pod/summary-consumer pod/summary-stranger secret/summary-tls secret/producer-ca configmap/summary-ca --wait=false >/dev/null
install_chart
kube get deployments -l app.kubernetes.io/component=composed-product -o json | jq -e '.items | length == 0' >/dev/null
wait_for 'composed product removal clears the registry' 120 probe --url http://dpc/api/v1/products --contains '"products":[]'
