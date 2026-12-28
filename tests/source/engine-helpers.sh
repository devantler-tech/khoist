#!/usr/bin/env bash
# Shared function definitions only; each selected module starts its own budget.
# Each engine acceptance module gets its own bounded budget.
engine_start_budget() {
	engine_started_at=$SECONDS
	engine_deadline=$((engine_started_at + 480))
}
# Report the shared acceptance budget, failing once the module has exhausted it.
engine_remaining() {
	local remaining=$((engine_deadline - SECONDS))
	if ((remaining <= 0)); then
		echo 'engine-provider acceptance exceeded its eight-minute bound' >&2
		return 1
	fi
	printf '%s\n' "$remaining"
}

# Bound each asynchronous observation to both its polling allowance and the remaining module budget.
engine_wait() {
	local description=$1 remaining
	shift
	remaining=$(engine_remaining)
	((remaining <= 45)) || remaining=45
	wait_for "$description" "$remaining" "$@"
}

# Check current-generation conditions before querying the registry projection.
engine_product_ready() {
	local product=$1 status=$2 reason=$3
	kube get dataproduct "$product" -o json | jq -e --arg status "$status" --arg reason "$reason" '
    . as $product |
    ([.status.conditions[]? | select(.type == "Ready" or .type == "SourceReady") |
      select(.status == $status and .observedGeneration == $product.metadata.generation)] | length == 2) and
    any(.status.conditions[]?; .type == "SourceReady" and .reason == $reason)' >/dev/null &&
		registry_ready "$(if [[ "$status" == True ]]; then echo true; else echo false; fi)" "$product"
}

# Record the external identities and refuse deletion or adoption by the product.
engine_retained_source_uids() {
	local product_uid=$1 source_ref=$2 publication_ref=$3 diagnostic=$4
	kube get "$source_ref" "$publication_ref" -o json |
		jq -ceS --arg product_uid "$product_uid" --arg diagnostic "$diagnostic" '
    if (.items | length) == 2 and all(.items[];
      .metadata.uid != null and .metadata.uid != "" and .metadata.deletionTimestamp == null and
      all(.metadata.ownerReferences[]?; .uid != $product_uid))
    then [.items[] | {key: (.kind + "/" + .metadata.name), value: .metadata.uid}] | from_entries
    else error($diagnostic) end'
}

# Wait for gate changes to reach the actual controller Deployment within the shared budget.
engine_rollout() {
	local remaining
	remaining=$(engine_remaining)
	((remaining <= 60)) || remaining=60
	kube --request-timeout=0 rollout status deployment/dpc --timeout="${remaining}s"
}

# Prevent a stuck finalizer from turning a lifecycle assertion into an unbounded deletion wait.
engine_delete() {
	local remaining
	remaining=$(engine_remaining)
	((remaining <= 20)) || remaining=20
	kube delete "$@" --wait=true --timeout="${remaining}s"
}

# Serve one synthetic operator API in the disposable cluster, labeled with its owning fixture.
engine_install_fixture_api() {
	local fixture=$1 group=$2 kind=$3 plural=$4 singular=$5
	cat <<YAML | kubectl --request-timeout=15s apply -f -
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: $plural.$group
  labels:
    data.devantler.tech/test-fixture: $fixture
spec:
  group: $group
  names:
    kind: $kind
    plural: $plural
    singular: $singular
  scope: Namespaced
  versions:
    - name: v1
      served: true
      storage: true
      subresources:
        status: {}
      schema:
        openAPIV3Schema:
          type: object
          properties:
            spec:
              type: object
              x-kubernetes-preserve-unknown-fields: true
            status:
              type: object
              x-kubernetes-preserve-unknown-fields: true
YAML
	kubectl --request-timeout=0 wait "crd/$plural.$group" --for=condition=Established --timeout=30s
}

# Count server-side schema rejection only; transport and authorization errors must fail acceptance.
engine_reject() {
	local description=$1 filter=$2
	: "${engine_product_file:?selected family product fixture required}"
	: "${test_dir:?owned fixture required}"
	jq "$filter" "$engine_product_file" >"$test_dir/engine-invalid.json"
	if kube apply --dry-run=server -f "$test_dir/engine-invalid.json" >"$test_dir/engine-admission.log" 2>&1; then
		echo "engine admission unexpectedly accepted: $description" >&2
		return 1
	fi
	# A transport or authorization failure must not count as a validation rejection.
	case "$(cat "$test_dir/engine-admission.log")" in
	*'(Invalid)'* | *'is invalid:'*) ;;
	*)
		cat "$test_dir/engine-admission.log" >&2
		echo "engine admission did not report validation failure: $description" >&2
		return 1
		;;
	esac
	echo "PASS: engine admission rejects $description"
}
