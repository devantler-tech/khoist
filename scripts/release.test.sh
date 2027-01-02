#!/bin/sh
set -eu

repo_root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
workflow="$repo_root/.github/workflows/cd.yaml"
release_workflow="$repo_root/.github/workflows/release.yaml"
quickstart_workflow="$repo_root/.github/workflows/quickstart.yaml"
windows_workflow="$repo_root/.github/workflows/windows-product-check.yaml"
deployment="$repo_root/deploy/deployment.yaml"
deploy_kustomization="$repo_root/deploy/kustomization.yaml"
deploy_namespace="$repo_root/deploy/namespace.yaml"
deploy_rbac="$repo_root/deploy/rbac.yaml"
deploy_network_policy="$repo_root/deploy/network-policy.yaml"
generated_rbac="$repo_root/config/rbac/role.yaml"
generated_crd="$repo_root/config/crd/bases/data.devantler.tech_dataproducts.yaml"
deploy_crd="$repo_root/deploy/data.devantler.tech_dataproducts.yaml"
chart_crd="$repo_root/charts/data-product-controller/crds/data.devantler.tech_dataproducts.yaml"

fail() {
	printf '%s\n' "release contract test failed: $1" >&2
	exit 1
}

command -v yq >/dev/null 2>&1 || fail 'yq is required to validate release manifests'

yq -e '.jobs.release.with.disable-issue-side-effects | ((tag == "!!bool") and (. == true))' "$release_workflow" >/dev/null ||
	fail 'release must disable success/failure hooks that write to issues and pull requests'
yq -e '.jobs.release.permissions | (((.issues // "none") == "none") and ((."pull-requests" // "none") == "none"))' "$release_workflow" >/dev/null ||
	fail 'release must not grant issue or pull-request access after disabling their hooks'
yq -e '.jobs.release.permissions | ((.contents == "write") and (."id-token" == "write"))' "$release_workflow" >/dev/null ||
	fail 'release must retain contents and identity permissions for publication'

# A published release is immutable, so release.yaml creates a draft and cd.yaml attaches the tested
# downloads before it publishes. One half without the other leaves every release unfinished.
yq -p json -o yaml -e '[.plugins[] | select(tag == "!!seq" and .[0] == "@semantic-release/github") | .[1].draftRelease] | (length == 1 and .[0] == true)' "$repo_root/.releaserc" >/dev/null ||
	fail 'release must create a draft, so that its downloads can be attached'
yq -e '.jobs."publish-release" | (((.needs | sort | join(" ")) == "mac-product-check quickstart-bundle windows-product-check") and (.permissions | (length == 1 and .contents == "write")))' "$workflow" >/dev/null ||
	fail 'CD must publish the draft release after its downloads, with contents access only'
yq -e '[.jobs."publish-release".steps[] | select(.run != null) | .run | select(test("gh release upload") and test("draft=false"))] | length == 1' "$workflow" >/dev/null ||
	fail 'CD must attach the bundle and publish the draft in one step'
yq -e '.jobs."quickstart-bundle".permissions | (length == 1 and .contents == "read")' "$workflow" >/dev/null ||
	fail 'CD must build the quickstart bundle without write access'
yq -e '.jobs."mac-product-check".permissions | (length == 1 and .contents == "read")' "$workflow" >/dev/null ||
	fail 'CD must build the checker for Mac without write access'
yq -e '.jobs."windows-product-check" | [
	(.uses == "./.github/workflows/windows-product-check.yaml"),
	(.permissions | (length == 1 and .contents == "read")),
	(.with.release-archive == true)
] | all' "$workflow" >/dev/null ||
	fail 'CD must run the shared Windows check and request tested archives'
yq -e '.jobs."windows-quickstart" | [
	(.uses == "./.github/workflows/windows-product-check.yaml"),
	(.permissions | (length == 1 and .contents == "read")),
	((.with.release-archive // false) == false)
] | all' "$quickstart_workflow" >/dev/null ||
	fail 'the quickstart must run the same Windows check without uploading release archives'

# shellcheck disable=SC2016 # Literal GitHub matrix and workflow expressions.
yq -e '.jobs.check | [
	((.strategy.matrix.include | [.[] | [.arch, .runner, .setup_arch] | join(":")] | sort | join(" "))
		== "amd64:windows-latest:x64 arm64:windows-11-arm:arm64"),
	(.runs-on == "${{ matrix.runner }}"),
	(.permissions | (length == 1 and .contents == "read")),
	([.steps[] | select(.with.architecture == "${{ matrix.setup_arch }}")] | length == 1),
	([.steps[] | select(.if == "${{ !inputs.release-archive }}" and .run == "bash scripts/quickstart-windows.test.sh")] | length == 1)
] | all' "$windows_workflow" >/dev/null ||
	fail 'the Windows workflow must test both native architectures and exercise the guide in CI'
archives=$(yq -r '.jobs."publish-release".env.ARCHIVES' "$workflow")
expected_archives=$(printf '%s\n' khoist-product-check-darwin-amd64 khoist-product-check-darwin-arm64 khoist-product-check-linux-amd64 khoist-product-check-linux-arm64 khoist-product-check-windows-amd64 khoist-product-check-windows-arm64 khoist-quickstart-linux-amd64 khoist-quickstart-linux-arm64)
[ "$(printf '%s\n' "$archives" | tr ' ' '\n' | LC_ALL=C sort)" = "$expected_archives" ] ||
	fail 'CD must publish the Linux, Mac and Windows checker archives and both quickstart bundles'
for mac_workflow in "$workflow" "$quickstart_workflow"; do
	yq -e '(.jobs."mac-product-check".strategy.matrix.include | [.[] | [.arch, .runner] | join(":")] | sort | join(" ")) == "amd64:macos-15-intel arm64:macos-latest"' "$mac_workflow" >/dev/null ||
		fail 'CD and the quickstart must both exercise the checker on native Intel and Apple Silicon runners'
done
# shellcheck disable=SC2016 # Literal GitHub matrix expression.
yq -e '.jobs."mac-product-check".steps | [.[] | select((.run // "" | test("scripts/product-check-archive[.]test[.]sh")) or (.with.name == "khoist-product-check-darwin-${{ matrix.arch }}"))] | (length == 2 and (.[0].run != null) and (.[1].with.name != null))' "$workflow" >/dev/null ||
	fail 'CD must test each Mac checker archive before handing it to the release'
# shellcheck disable=SC2016 # Literal GitHub matrix expression.
yq -e '.jobs."quickstart-bundle".steps | [.[] | select((.run // "" | test("scripts/product-check-archive[.]test[.]sh")) or (.with.name == "khoist-product-check-linux-${{ matrix.arch }}"))] | (length == 2 and (.[0].run != null) and (.[1].with.name != null))' "$workflow" >/dev/null ||
	fail 'CD must test the Linux checker archive before handing it to the release'
# shellcheck disable=SC2016 # Literal GitHub matrix and workflow expressions.
yq -e '.jobs.check.steps | [.[] | select(
	(.shell == "bash" and .env.ARCH == "${{ matrix.arch }}"
		and ((.run // "") | contains("scripts/product-check-windows-archive.test.sh \"$output\" \"$ARCH\"")))
	or (.with.name == "khoist-product-check-windows-${{ matrix.arch }}")
)] | [
	(length == 2),
	(.[0].run != null and .[0].if == null),
	(.[1].if == "${{ inputs.release-archive }}" and .[1].with.if-no-files-found == "error")
] | all' "$windows_workflow" >/dev/null ||
	fail 'CD must test each Windows checker archive in PowerShell before handing it to the release'

# Releases are signed as this repository's own cd.yaml on the release tag
# (devantler-tech/monorepo ADR 0017): the publish action must run directly in
# this job, never inside a reusable workflow whose identity the signature would name.
yq -e '.jobs.publish | has("uses") | not' "$workflow" >/dev/null ||
	fail 'CD must not sign through a reusable publisher workflow'
yq -e '[.jobs.publish.steps[] | select(has("uses") and (.uses | test("^devantler-tech/[.]github/actions/publish-app@")))] | length == 1' "$workflow" >/dev/null ||
	fail 'CD must publish with exactly one publish-app action step'
yq -e '.jobs.publish.steps[] | select(has("uses") and (.uses | test("^devantler-tech/[.]github/actions/publish-app@"))) | .uses | test("^devantler-tech/[.]github/actions/publish-app@[0-9a-f]{40}$")' "$workflow" >/dev/null ||
	fail 'CD must pin the publish-app action to a full commit SHA'
yq -e '.jobs.publish.steps[] | select(has("uses") and (.uses | test("^devantler-tech/[.]github/actions/publish-app@"))) | .with | ((.["app-name"] == "data-product-controller") and ((.mode // "deployment") == "deployment") and (has("oci-name") | not))' "$workflow" >/dev/null ||
	fail 'CD must build the controller image and pin it into the data-product-controller container'
yq -e '.jobs.publish.steps[] | select(has("uses") and (.uses | test("^devantler-tech/[.]github/actions/publish-app@"))) | .with.platforms == "linux/amd64,linux/arm64"' "$workflow" >/dev/null ||
	fail 'CD must publish the controller image for amd64 and arm64'
yq -e '.jobs.publish.steps[0].uses | test("^actions/checkout@[0-9a-f]{40}$")' "$workflow" >/dev/null ||
	fail 'CD must check out the release source before publishing'
# shellcheck disable=SC2016 # ${{ github.sha }} is the literal workflow expression, not a shell expansion.
yq -e '.jobs.publish.steps[0].with | ((.["persist-credentials"] | ((tag == "!!bool") and (. == false))) and (.ref == "${{ github.sha }}"))' "$workflow" >/dev/null ||
	fail 'CD must check out the tagged commit without a persisted credential'
yq -e '.jobs.publish.permissions | ((length == 3) and (.contents == "read") and (.packages == "write") and (."id-token" == "write"))' "$workflow" >/dev/null ||
	fail 'CD publication must hold only checkout, package and signing permissions'
yq -e '.jobs.publish.concurrency["cancel-in-progress"] | ((tag == "!!bool") and (. == false))' "$workflow" >/dev/null ||
	fail 'CD publications must be serialized without cancellation'
yq -e '.jobs.publish.concurrency.queue == "max"' "$workflow" >/dev/null ||
	fail 'CD must retain pending release publications instead of replacing them'
# shellcheck disable=SC2016 # Literal GitHub expression: the old and new publisher share this lock.
yq -e '.jobs.publish.concurrency.group == "publish-verified-${{ github.repository }}"' "$workflow" >/dev/null ||
	fail 'CD must share the previous publisher lock to protect mutable aliases during the transition'

smoke=$(yq '.jobs.smoke.steps[] | select(.run != null) | .run' "$workflow")
# shellcheck disable=SC2016 # $RELEASE_TAG is the literal workflow variable, not a shell expansion.
printf '%s\n' "$smoke" | grep -F -- '--certificate-identity "https://github.com/devantler-tech/khoist/.github/workflows/cd.yaml@refs/tags/$RELEASE_TAG"' >/dev/null ||
	fail 'published-image verification must trust only this repository'"'"'s cd.yaml on the release tag'
if printf '%s\n' "$smoke" | grep -F 'publish-app.yaml' >/dev/null; then
	fail 'published-image verification must not trust the shared publisher'
fi

[ -f "$deployment" ] || fail 'deploy/deployment.yaml is required by publish-app'
cmp "$generated_crd" "$deploy_crd" || fail 'published and generated CRDs differ'
cmp "$generated_crd" "$chart_crd" || fail 'chart and generated CRDs differ'
container_count=$(yq '[.spec.template.spec.containers[] | select(.name == "data-product-controller")] | length' "$deployment")
[ "$container_count" = '1' ] ||
	fail 'deployment must contain exactly one data-product-controller container'
[ "$(yq '.spec.template.spec.containers[] | select(.name == "data-product-controller") | .image' "$deployment")" = 'ghcr.io/devantler-tech/khoist:latest' ] ||
	fail 'publish-app must receive the expected mutable image placeholder'

[ "$(yq '.namespace' "$deploy_kustomization")" = 'data-product-system' ] ||
	fail 'deploy kustomization must target data-product-system'
[ "$(yq '[.resources[] | select(. == "namespace.yaml")] | length' "$deploy_kustomization")" = '1' ] ||
	fail 'deploy kustomization must create its namespace'
[ "$(yq '.kind' "$deploy_namespace")" = 'Namespace' ] ||
	fail 'deploy/namespace.yaml must define a Namespace'
[ "$(yq '.metadata.name' "$deploy_namespace")" = 'data-product-system' ] ||
	fail 'deploy namespace must be data-product-system'
[ "$(yq '.metadata.namespace' "$deployment")" = 'data-product-system' ] ||
	fail 'deployment must declare the target namespace for standalone scanners'
[ "$(yq '.spec.template.spec.securityContext.runAsUser' "$deployment")" = '65532' ] ||
	fail 'deployment must run with the nonroot image UID'
[ "$(yq '.spec.template.spec.securityContext.runAsGroup' "$deployment")" = '65532' ] ||
	fail 'deployment must run with the nonroot image GID'
[ "$(yq '.spec.template.spec.containers[0].resources.limits.cpu' "$deployment")" = '100m' ] ||
	fail 'deployment must set a CPU limit'
[ "$(yq '.kind' "$deploy_network_policy")" = 'NetworkPolicy' ] ||
	fail 'deploy/network-policy.yaml must define a NetworkPolicy'
[ "$(yq '.metadata.namespace' "$deploy_network_policy")" = 'data-product-system' ] ||
	fail 'deploy NetworkPolicy must target data-product-system'
[ "$(yq '[.resources[] | select(. == "network-policy.yaml")] | length' "$deploy_kustomization")" = '1' ] ||
	fail 'deploy kustomization must include the NetworkPolicy'
cluster_lease_rules=$(
	yq ea '[select(.kind == "ClusterRole") | .rules[] | select(.resources[] == "leases")] | length' "$deploy_rbac"
)
[ "$cluster_lease_rules" = '0' ] || fail 'deploy ClusterRole must not grant cross-namespace Lease access'
namespace_lease_rules=$(
	yq ea '[select(.kind == "Role") | .rules[] | select(.resources[] == "leases")] | length' "$deploy_rbac"
)
[ "$namespace_lease_rules" = '1' ] || fail 'deploy Role must grant Lease access in data-product-system'
generated_cluster_lease_rules=$(
	yq ea '[select(.kind == "ClusterRole") | .rules[] | select(.resources[] == "leases")] | length' "$generated_rbac"
)
[ "$generated_cluster_lease_rules" = '0' ] ||
	fail 'controller-gen output must not grant cross-namespace Lease access'
generated_namespace_lease_rules=$(
	yq ea '[select(.kind == "Role" and .metadata.namespace == "data-product-system") | .rules[] | select(.resources[] == "leases")] | length' "$generated_rbac"
)
[ "$generated_namespace_lease_rules" = '1' ] ||
	fail 'controller-gen output must grant Lease access only in data-product-system'

sh "$repo_root/scripts/chart-signing.test.sh"

printf '%s\n' 'release contract tests passed'
