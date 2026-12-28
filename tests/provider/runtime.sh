#!/usr/bin/env bash
# Shared operations for the disposable provider acceptance fixtures.

# kube bounds Kubernetes API requests to the disposable products namespace.
kube() { kubectl --request-timeout=15s -n products "$@"; }

# query runs the independent consumer assertion without database credentials.
query() { kube exec "${consumer_pod?}" -- /fixture probe "$@"; }

# stop_registry_forward stops the listener owned by the current fixture.
stop_registry_forward() {
	if [[ -n ${registry_forward_pid:-} ]]; then
		kill "$registry_forward_pid" 2>/dev/null || true
		wait "$registry_forward_pid" 2>/dev/null || true
	fi
}

# forward_registry forwards the current controller revision through a Ready registry pod.
forward_registry() {
	stop_registry_forward
	registry_port=''
	wait_for 'current controller revision has one Ready registry pod' registry_target_ready
	start_registry_forward
}

# capture_controller_logs collects complete current-replica logs before any replacement.
capture_controller_logs() {
	kube logs -l app.kubernetes.io/instance=dpc --all-containers=true --prefix=true --tail=-1 >>"${test_dir?}/controller.log"
}

# set_controller_gate changes one controller gate, then forwards the registry of the new rollout.
set_controller_gate() {
	local gate=$1 enabled=$2
	capture_controller_logs
	kube set env deployment/dpc "$gate=$enabled" >/dev/null
	bounded kubectl --request-timeout=0 -n products rollout status deployment/dpc --timeout="$(remaining)s"
	forward_registry
}

# registry_empty requires the removed descriptor to disappear from the served registry.
registry_empty() {
	kill -0 "$registry_forward_pid" 2>/dev/null || return 1
	curl --fail --silent --max-time 5 "http://127.0.0.1:$registry_port/api/v1/products" >"$test_dir/registry.json" || return 1
	jq -e '.products | type == "array" and length == 0' "$test_dir/registry.json" >/dev/null
}

# audit_reads counts completed controller GET requests within the current phase deadline.
audit_reads() {
	bounded docker exec "${control_node?}" cat /audit/log.json | jq -s '[.[] | select(.stage == "ResponseComplete" and .verb == "get")] | length'
}

# require_pinned_image checks the Ready container against its declared image and running digest.
require_pinned_image() {
	local selector=$1 container=$2 image=$3 digest=$4
	kube get pods -l "$selector" -o json | jq -e --arg container "$container" \
		--arg image "$image" --arg index "${image##*@}" --arg digest "$digest" '
    .items | length == 1 and all(.[];
      ([.spec.containers[] | select(.name == $container and .image == $image)] | length == 1) and
      ([.status.containerStatuses[] | select(.name == $container and .ready == true and .state.running != null) |
        select(.imageID | endswith($index) or endswith($digest))] | length == 1))' >/dev/null
}

# platform_digest resolves the unique Linux amd64 child of an immutable image index.
platform_digest() {
	local image=$1 file=$2
	bounded docker buildx imagetools inspect --raw "$image" >"$file" || return 1
	jq -er --arg immutable "${image##*@}" '
    if .manifests then
      [.manifests[] | select(.platform.os == "linux" and .platform.architecture == "amd64") | .digest] |
      if length == 1 then .[0] else error("expected exactly one amd64 image") end
    else $immutable end' "$file"
}

# make_certificate issues a disposable certificate for the explicitly named DNS identities.
make_certificate() {
	local name=$1 san=$2 organization=${3:-disposable-provider}
	openssl req -newkey rsa:2048 -nodes -subj "/CN=$name/O=$organization" \
		-keyout "$test_dir/tls/$name.key" -out "$test_dir/tls/$name.csr" >/dev/null 2>&1
	printf 'subjectAltName=%s\nextendedKeyUsage=serverAuth,clientAuth\n' "$san" >"$test_dir/tls/$name.ext"
	openssl x509 -req -days 1 -sha256 -CA "$test_dir/tls/ca.crt" -CAkey "$test_dir/tls/ca.key" -CAcreateserial \
		-in "$test_dir/tls/$name.csr" -extfile "$test_dir/tls/$name.ext" -out "$test_dir/tls/$name.crt" >/dev/null 2>&1
}
