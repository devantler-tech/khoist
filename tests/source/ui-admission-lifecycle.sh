#!/usr/bin/env bash
# Sourced only inside the disposable source acceptance harness.
: "${repo_root:?run through tests/source/run.sh}" "${test_dir:?run through tests/source/run.sh}"

# ui_admission_schema applies a verified released or candidate schema and preserves its identity.
ui_admission_schema() {
	local source=$1 expected=$2 uid=$3
	if [[ $source == *.raw ]]; then
		cp "$source" "$test_dir/ui-admission-schema.yaml"
	else
		helm show crds "$source" >"$test_dir/ui-admission-schema.yaml"
	fi
	publication_kube apply -f "$test_dir/ui-admission-schema.yaml" >/dev/null
	ui_admission_readback "$expected" "$uid"
}

ui_admission_readback() {
	local expected=$1 uid=$2
	case $expected in legacy | ratcheted | removed) ;; *) return 2 ;; esac
	publication_kube wait crd/dataproducts.data.devantler.tech --for=condition=Established --timeout=60s >/dev/null
	publication_kube get crd/dataproducts.data.devantler.tech -o json | jq -e \
		--arg uid "$uid" --arg expected "$expected" '
    .metadata.uid == $uid and .status.storedVersions == ["v1alpha1"] and
    (.spec.versions | length == 1) and (.spec.versions[0] |
      .name == "v1alpha1" and .served == true and .storage == true and
      (.schema.openAPIV3Schema.properties.spec.properties |
        if $expected == "removed" then (has("ui") | not)
        else .ui.type == "object" and
          (any(.ui["x-kubernetes-validations"][]?;
            .rule == "false" and .message == "API-only products do not support spec.ui; remove it")) ==
          ($expected == "ratcheted")
        end))' >/dev/null
}

# ui_admission_product_snapshot preserves status content while real rollout transition clocks may advance.
ui_admission_product_snapshot() {
	local phase=$1 previous=baseline
	case $phase in
	rollback) previous=candidate ;;
	restored) previous=rollback ;;
	esac
	publication_kube get dataproduct existing-export -o json | jq -Se '
    . as $product |
    select((.metadata.uid | type == "string" and length > 0) and .metadata.deletionTimestamp == null and
      (.spec | has("ui") | not) and
      .status.observedGeneration == .metadata.generation and
      any(.status.conditions[]; .type == "Ready" and .status == "True") and
      any(.status.conditions[]; .type == "ConnectorReady" and .status == "True") and
      all(.status.conditions[]; .observedGeneration == $product.metadata.generation and
        (.lastTransitionTime | fromdateiso8601 | type == "number"))) |
    {uid:.metadata.uid,spec:.spec,status:.status}' >"$test_dir/ui-admission-$phase-raw-product.json"
	# Keep the complete observation. Only the comparison permits transition clocks
	# to advance when actual workload rollouts temporarily change availability.
	jq -S '.status.conditions |= (sort_by(.type) | map(del(.lastTransitionTime)))' \
		"$test_dir/ui-admission-$phase-raw-product.json" >"$test_dir/ui-admission-$phase-product.json"
	if [[ $phase == after-crd-apply ]]; then
		cmp "$test_dir/ui-admission-baseline-raw-product.json" "$test_dir/ui-admission-$phase-raw-product.json"
	elif [[ $phase != baseline ]]; then
		cmp "$test_dir/ui-admission-baseline-product.json" "$test_dir/ui-admission-$phase-product.json"
		jq -e --slurpfile before "$test_dir/ui-admission-$previous-raw-product.json" '
      . as $after | all($before[0].status.conditions[]; . as $old |
        any($after.status.conditions[]; .type == $old.type and
          (.lastTransitionTime | fromdateiso8601) >= ($old.lastTransitionTime | fromdateiso8601)))' \
			"$test_dir/ui-admission-$phase-raw-product.json" >/dev/null
	fi
}

# ui_admission_release_lifecycle starts from the latest signed release and never substitutes a reconstructed chart.
ui_admission_release_lifecycle() {
	: "${product_digest:?immutable candidate image required}" "${candidate_chart:?packaged candidate required}"
	local release_dir=$test_dir/ui-admission-release allowance image runtime version revision crd_uid saved_revision=0 previous_revision=0 phase
	allowance=$(publication_budget)
	((allowance <= 180)) || allowance=180
	bash "$repo_root/scripts/verify-release-artifacts.sh" --profile khoist --tag v9.0.15 \
		--source-sha 90945400307a30a9de5c56aae11b6b7e8e692065 \
		--image-digest sha256:e19eebc960af47442b583ff547fcf1ecef80cc574c1825599485fc93669a7764 \
		--chart-digest sha256:56bcec6934e9ae1564928de6b0e145a18c7948c3566de5abd676782506f6037f \
		--publisher-repository devantler-tech/khoist --publisher-sha 90945400307a30a9de5c56aae11b6b7e8e692065 \
		--platform linux/amd64 --output-dir "$release_dir" --timeout "$allowance"
	jq -se 'length == 1 and (.[0] | .complete == true and .tag == "v9.0.15" and
    .releaseProfile == "khoist" and .sourceSHA == "90945400307a30a9de5c56aae11b6b7e8e692065" and
    .imageDigest == "sha256:e19eebc960af47442b583ff547fcf1ecef80cc574c1825599485fc93669a7764" and
    .chartDigest == "sha256:56bcec6934e9ae1564928de6b0e145a18c7948c3566de5abd676782506f6037f" and
    .publisherRepository == "devantler-tech/khoist" and
    .publisherSHA == .sourceSHA and .platform == "linux/amd64")' "$release_dir/release.json" >/dev/null
	crd_uid=$(publication_kube get crd/dataproducts.data.devantler.tech -o json | jq -er '.metadata.uid | select(length > 0)')
	ui_admission_schema "$release_dir/release-chart.tgz" ratcheted "$crd_uid"

	for phase in baseline candidate rollback restored; do
		if [[ $phase == baseline || $phase == rollback ]]; then
			version=9.0.15
			image=$(jq -er '.imageReference' "$release_dir/release.json")
			runtime=$(jq -er '.runtimeDigest' "$release_dir/release.json")
		else
			version=$(helm show chart "$candidate_chart" | yq -r '.version')
			image="localhost:5055/data-product-controller@$product_digest"
			runtime=$product_digest
		fi
		if [[ $phase == candidate ]]; then
			ui_admission_schema "$candidate_chart" removed "$crd_uid"
			ui_admission_product_snapshot after-crd-apply
		fi
		if [[ $phase == rollback ]]; then
			publication_helm rollback dpc "$saved_revision" --wait --timeout 240s >/dev/null
		else
			local chart=$candidate_chart
			[[ $phase != baseline ]] || chart=$release_dir/release-chart.tgz
			jq --arg repository "${image%@*}" --arg digest "${image##*@}" '
        .image.repository=$repository | .image.digest=$digest |
        .httpSource.enabled=true | .connectorReadiness.enabled=true' "$test_dir/values.yaml" >"$test_dir/ui-admission-values.json"
			publication_helm upgrade dpc "$chart" --reset-values --skip-crds --values "$test_dir/ui-admission-values.json" \
				--post-renderer "$repo_root/tests/source/trust-test-ca.sh" --wait --timeout 240s >/dev/null
		fi
		revision=$(helm_installed_revision dpc "$version" "$image" khoist)
		((revision > previous_revision))
		if [[ $phase == baseline ]]; then
			saved_revision=$revision
			publication_helm get manifest dpc --revision "$revision" >"$test_dir/ui-admission-baseline-manifest.yaml"
		else
			# Helm rollback retains the candidate CRD and restores the baseline workload manifest.
			ui_admission_readback removed "$crd_uid"
			if [[ $phase == rollback ]]; then
				publication_helm get manifest dpc --revision "$revision" >"$test_dir/ui-admission-rollback-manifest.yaml"
				cmp "$test_dir/ui-admission-baseline-manifest.yaml" "$test_dir/ui-admission-rollback-manifest.yaml"
			fi
		fi
		wait_for "UI schema removal $phase preserves current product readiness" 240 readiness True true
		installed_observation "ui-admission-$phase" "$image" "$runtime" KHoist
		installed_query_check
		publication_kube annotate dataproduct existing-export "example.com/admission-phase=$phase" --overwrite >/dev/null
		ui_admission_product_snapshot "$phase"
		previous_revision=$revision
		echo "PASS: signed Stage 1 to Stage 2 $phase revision $revision preserves product identity, specification, status and live readiness"
	done
}
