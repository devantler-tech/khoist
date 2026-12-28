#!/usr/bin/env bash
set -euo pipefail

repo_root=$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)
source "$repo_root/tests/provider/prerequisites.sh"
[[ $(uname -m) == x86_64 ]] || {
	echo 'Percona UBI10 acceptance requires an amd64 x86-64-v3 runner' >&2
	exit 1
}
for capability in avx2 bmi1 bmi2 fma; do
	grep -qw "$capability" /proc/cpuinfo || {
		echo "runner lacks required CPU capability: $capability" >&2
		exit 1
	}
done
echo 'PASS: runner supports the documented Percona x86-64-v3 CPU profile'

provider_name=percona
product_name=document-product
product_id=urn:example:documents
consumer_pod=document-consumer
source_api_group=psmdb.percona.com
source_resource=perconaservermongodbs
# The startup probe needs a longer cleanup reserve than the other providers.
cleanup_seconds=240
source "$repo_root/tests/provider/common.sh"

# provider_diagnostics keeps startup evidence bounded and leaves the original failure intact.
provider_diagnostics() {
	timeout --signal=TERM --kill-after=1s 15s bash \
		"$repo_root/tests/provider/percona-diagnostics.sh" "$KUBECONFIG"
}

# provider_startup_probe spends only spare cleanup time on a database that failed before logging.
provider_startup_probe() {
	local probe_budget
	kubectl --request-timeout=10s -n products get dataproduct document-product -o json |
		jq '{generation:.metadata.generation,conditions:.status.conditions}' || true
	[[ ! -f "$test_dir/forward.log" ]] || cat "$test_dir/forward.log" >&2
	# A start that fails before the database logs anything leaves empty logs.
	# Start it once more in a label-free copy to name the failing entrypoint line,
	# using only the reserve left after the 155s cluster deletion and node removal.
	probe_budget=$((phase_deadline - SECONDS - 160))
	((probe_budget <= 75)) || probe_budget=75
	if ((probe_budget >= 20)); then
		PERCONA_PROBE_ATTEMPTS=$(((probe_budget - 15) / 3)) timeout --signal=TERM --kill-after=2s \
			"$((probe_budget - 2))s" bash "$repo_root/tests/provider/percona-entry-probe.sh" "$KUBECONFIG" || true
	else
		echo '{"probe":"entrypoint","outcome":"SkippedForCleanupReserve"}'
	fi
}
# Require actual operator-reported readiness for the one-member replica set.
database_ready() {
	kube get perconaservermongodb documents -o json | jq -e '
    .spec.pause == false and .status.state == "ready" and .status.size == 1 and .status.ready == 1' >/dev/null
}
# Bind the independent credential publication to the observed source identity.
bind_publication() {
	local uid=$1
	kube patch secret documents-reader --type=merge -p \
		"$(jq -nc --arg uid "$uid" '{metadata:{ownerReferences:[{apiVersion:"psmdb.percona.com/v1",kind:"PerconaServerMongoDB",name:"documents",uid:$uid}]}}')" >/dev/null
}
# Capture source, application credential and persistent-volume identities without Secret data.
retained_identities() {
	kube get perconaservermongodb,secret,pvc -o json |
		jq -ceS '[.items[] | select(.kind == "PersistentVolumeClaim" or
      (.kind == "PerconaServerMongoDB" and .metadata.name == "documents") or
      (.kind == "Secret" and .metadata.name == "documents-reader")) |
      {kind, name:.metadata.name, uid:.metadata.uid, deleting:.metadata.deletionTimestamp}] |
      if length >= 3 and all(.[]; .uid != null and .deleting == null) then sort_by(.kind,.name) else error("retention incomplete") end'
}
start_cluster dpc-percona

# Integrity-checked packages install their real CRDs; no fabricated status is written.
for chart in psmdb-operator psmdb-operator-crds; do
	bounded curl --fail --location --retry 5 --retry-all-errors --max-time 120 --output "$test_dir/$chart.tgz" \
		"https://github.com/percona/percona-helm-charts/releases/download/$chart-1.23.0/$chart-1.23.0.tgz"
done
printf '%s  %s\n' \
	1b3c74e100e80a17d7333bada040116c8dfca9c7340548c3f3d6925d7574b81e "$test_dir/psmdb-operator.tgz" \
	c83347339fd456ba5cfe255b5a459ffa60771eb790d74dfc566c1ca2c15fb306 "$test_dir/psmdb-operator-crds.tgz" | sha256sum --check -
bounded helm upgrade --install percona-crds "$test_dir/psmdb-operator-crds.tgz" --namespace products
bounded kubectl --request-timeout=0 wait crd/perconaservermongodbs.psmdb.percona.com --for=condition=Established --timeout="$(remaining)s"
bounded helm upgrade --install percona "$test_dir/psmdb-operator.tgz" --namespace products --skip-crds \
	--set image.tag=1.23.0@sha256:feaff989e25346716d85be9ea918593f89ad7481d30e033df21e0a764a6a484e \
	--set disableTelemetry=true --set resources.requests.cpu=100m --set resources.requests.memory=256Mi \
	--set resources.limits.cpu=500m --set resources.limits.memory=512Mi

mkdir "$test_dir/tls"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -sha256 -subj /CN=disposable-provider-ca \
	-keyout "$test_dir/tls/ca.key" -out "$test_dir/tls/ca.crt" >/dev/null 2>&1
make_certificate documents 'DNS:documents-rs0,DNS:documents-rs0.products,DNS:documents-rs0.products.svc,DNS:documents-rs0.products.svc.cluster.local,DNS:*.documents-rs0.products.svc.cluster.local,DNS:localhost'
make_certificate document-query 'DNS:document-query.products.svc.cluster.local'
make_certificate document-client 'DNS:document-query.products.svc.cluster.local' disposable-application
for secret in documents-ssl documents-ssl-internal document-query-tls document-client-tls; do
	certificate=documents
	case $secret in
	document-query-tls) certificate=document-query ;;
	document-client-tls) certificate=document-client ;;
	esac
	kube create secret generic "$secret" --from-file=ca.crt="$test_dir/tls/ca.crt" \
		--from-file=tls.crt="$test_dir/tls/$certificate.crt" --from-file=tls.key="$test_dir/tls/$certificate.key" >/dev/null
done
printf 'synthetic-reader-original' >"$test_dir/reader-password"
printf 'synthetic-writer-password' >"$test_dir/writer-password"
kube create secret generic documents-reader --from-file=password="$test_dir/reader-password" >/dev/null
kube create secret generic documents-stale-reader --from-file=password="$test_dir/reader-password" >/dev/null
kube create secret generic documents-writer --from-file=password="$test_dir/writer-password" >/dev/null
kube apply -f "$repo_root/tests/provider/percona.yaml" >/dev/null
kube apply -f "$repo_root/tests/provider/network-policy.yaml" >/dev/null

phase 'operator and database startup' 600
server_digest=$(platform_digest 'percona/percona-server-mongodb@sha256:53f89c001997627554e6afc0feb5906209ba109f4f98c62f2ca8456c214af60c' "$test_dir/server-index.json")
operator_digest=$(platform_digest 'percona/percona-server-mongodb-operator@sha256:feaff989e25346716d85be9ea918593f89ad7481d30e033df21e0a764a6a484e' "$test_dir/operator-index.json")
bounded kubectl --request-timeout=0 -n products rollout status deployment/percona-psmdb-operator --timeout="$(remaining)s"
wait_for 'real operator reports the managed TLS replica set ready' database_ready
kube get pods -o json | jq '[.items[] | {name:.metadata.name,uid:.metadata.uid,images:[.status.containerStatuses[]? | {name,imageID}]}]'
# CRI may report either the immutable multi-platform index or its selected
# manifest. Require the exact declared pin, one running container and a node
# architecture present exactly once in the verified index.
kubectl --request-timeout=15s get node "$control_node" -o json | jq -e \
	'.status.nodeInfo.architecture == "amd64" and .status.nodeInfo.operatingSystem == "linux"' >/dev/null
for component in server operator; do
	if [[ $component == server ]]; then
		selector=app=document-database
		container=mongod
		image=percona/percona-server-mongodb:8.0.26-11@sha256:53f89c001997627554e6afc0feb5906209ba109f4f98c62f2ca8456c214af60c
		digest=$server_digest
	else
		selector=app.kubernetes.io/name=psmdb-operator
		container=psmdb-operator
		image=percona/percona-server-mongodb-operator:1.23.0@sha256:feaff989e25346716d85be9ea918593f89ad7481d30e033df21e0a764a6a484e
		digest=$operator_digest
	fi
	require_pinned_image "$selector" "$container" "$image" "$digest"
done
kubectl --request-timeout=15s version -o json | jq '.serverVersion'
kube get perconaservermongodb documents -o json | jq '{uid:.metadata.uid,finalizers:.metadata.finalizers,state:.status.state,ready:.status.ready}'
export DPC_PROVIDER_FIXTURE_IMAGE="$fixture_image"
yq 'with(select(.kind == "Deployment"); .spec.template.spec.containers[0].image=strenv(DPC_PROVIDER_FIXTURE_IMAGE)) |
  with(select(.kind == "Pod"); .spec.containers[0].image=strenv(DPC_PROVIDER_FIXTURE_IMAGE))' \
	"$repo_root/tests/provider/workloads.yaml" | kube apply -f - >/dev/null
bounded kubectl --request-timeout=0 -n products rollout status deployment/document-query --timeout="$(remaining)s"
bounded kubectl --request-timeout=0 -n products wait pod/document-writer pod/document-consumer --for=condition=Ready --timeout="$(remaining)s"
bounded kubectl --request-timeout=0 -n products exec document-writer -- /fixture seed
wait_for 'reader returns the seeded record through verified HTTPS' query
query contract
bounded kubectl --request-timeout=0 -n products exec deployment/document-query -- /fixture privileges
echo 'PASS: real reader cannot insert, update, delete or manage privileges'
# The same consumer must lose and regain query access when its policy identity changes.
kube label pod document-consumer app=unapproved --overwrite >/dev/null
wait_for 'NetworkPolicy times out the unapproved consumer without an HTTP response' query denied
kube label pod document-consumer app=document-consumer --overwrite >/dev/null
wait_for 'authorized consumer regains the same query path' query

phase 'released and current controller publication' 240
install_controller ghcr.io/devantler-tech/data-product-controller 1.14.0 "${released_image##*@}"
yq 'with(select(.kind == "RoleBinding"); .subjects[0].name="dpc" | .subjects[0].namespace="products")' \
	"$repo_root/docs/examples/document-provider-observer-rbac.yaml" | kube apply -f - >/dev/null
yq '.spec.outputs[0].url="https://document-query.products.svc.cluster.local:8443/api/documents" |
  .spec.outputs[0].contractUrl="https://document-query.products.svc.cluster.local:8443/openapi.json"' \
	"$repo_root/docs/examples/document-provider-product.yaml" | kube apply -f - >/dev/null
wait_for 'missing independent publication ownership blocks readiness' product_ready False ConnectionOwnerMismatch
source_uid=$(kube get perconaservermongodb documents -o jsonpath='{.metadata.uid}')
bind_publication "$source_uid"
wait_for 'binding the current UID restores source and registry readiness' product_ready True SourceReady
query
echo 'PASS: signed released v1.14.0 controller observes the real source and application publication'
install_controller dpc-percona "$cluster_name" ''
wait_for 'current PR controller preserves real source and query readiness' product_ready True SourceReady
query
[[ $(audit_reads) -gt 0 ]] || {
	echo 'API audit observation produced no data' >&2
	exit 1
}
query_pod_uid=$(kube get pod -l app=document-query -o jsonpath='{.items[0].metadata.uid}')
secret_uid=$(kube get secret documents-reader -o jsonpath='{.metadata.uid}')

phase 'actual source pause' 120
kube patch perconaservermongodb documents --type=merge -p '{"spec":{"pause":true}}' >/dev/null
wait_for 'pause withdraws current product readiness' product_ready False
wait_for 'pause stops the real published query' query outage

phase 'resume, rotation and retained source recreation' 600
kube patch perconaservermongodb documents --type=merge -p '{"spec":{"pause":false}}' >/dev/null
wait_for 'real source resumes' database_ready
wait_for 'same persisted record remains queryable after resume' query
wait_for 'resume restores current product readiness' product_ready True SourceReady
printf 'synthetic-reader-replacement' >"$test_dir/reader-password"
kube create secret generic documents-reader --from-file=password="$test_dir/reader-password" --dry-run=client -o yaml | kube apply -f - >/dev/null
wait_for 'operator rejects the stale password with authentication code 18' kube exec deployment/document-query -- /fixture stale-password
wait_for 'unchanged workload reads the rotated projection' query
[[ $(kube get secret documents-reader -o jsonpath='{.metadata.uid}') == "$secret_uid" ]]
[[ $(kube get pod -l app=document-query -o jsonpath='{.items[0].metadata.uid}') == "$query_pod_uid" ]]
wait_for 'rotation preserves metadata publication readiness' product_ready True SourceReady

before_recreation=$(retained_identities)
# Orphan deletion preserves the independently managed PVC and publication. The operator's
# orderly-pod finalizer stops its own workloads; no PVC deletion finalizer is installed.
bounded kubectl --request-timeout=0 -n products delete perconaservermongodb documents --cascade=orphan --timeout="$(remaining)s"
kube apply -f "$repo_root/tests/provider/percona.yaml" >/dev/null
new_uid=$(kube get perconaservermongodb documents -o jsonpath='{.metadata.uid}')
[[ $new_uid != "$source_uid" ]]
wait_for 'recreated real source becomes available' database_ready
wait_for 'old publication UID is rejected' product_ready False ConnectionOwnerMismatch
bind_publication "$new_uid"
wait_for 'new publication UID restores readiness' product_ready True SourceReady
wait_for 'recreated source still returns the same retained record' query
after_recreation=$(retained_identities)
[[ "$(jq -c 'map(select(.kind != "PerconaServerMongoDB"))' <<<"$before_recreation")" == "$(jq -c 'map(select(.kind != "PerconaServerMongoDB"))' <<<"$after_recreation")" ]]

phase 'disabled gates and independent retention' 240
for gate in PROVISIONED_SOURCES_ENABLED ENGINE_PROVIDERS_ENABLED; do
	reason=SourceFeatureDisabled
	[[ $gate != ENGINE_PROVIDERS_ENABLED ]] || reason=EngineProviderFeatureDisabled
	set_controller_gate "$gate" false
	wait_for 'disabled gate appears in current conditions and registry' product_ready False "$reason"
	disabled_without_reads "$reason"
	query
	set_controller_gate "$gate" true
	wait_for 'restored gate republishes the current source' product_ready True SourceReady
done
before_delete=$(retained_identities)
kube delete dataproduct document-product --wait=false >/dev/null
wait_for 'deleted descriptor is removed from the registry' registry_empty
wait_for 'deleting only the descriptor retains queryable independent data' query
[[ $before_delete == "$(retained_identities)" ]]
echo 'PASS: source, publication and PVC identities survive DataProduct deletion'

# Fixed synthetic values must not enter either control-plane projection or controller logs.
capture_controller_logs
for marker in synthetic-reader-original synthetic-reader-replacement synthetic-writer-password persistent-document; do
	if grep -Fq "$marker" "$test_dir/controller.log" "$test_dir/products-seen.jsonl" "$test_dir/registry-seen.jsonl"; then
		echo 'control-plane output contains data-plane fixture content' >&2
		exit 1
	fi
done
require_read_only_source_audit '[{"group":"psmdb.percona.com","resource":"perconaservermongodbs","name":"documents"},{"group":"","resource":"secrets","name":"documents-reader"}]'
echo 'PASS: complete real Percona query, privilege and lifecycle acceptance'
bounded docker stats --no-stream --format 'Owned cluster CPU={{.CPUPerc}} memory={{.MemUsage}}' "$control_node"
