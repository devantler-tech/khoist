#!/bin/sh
set -eu

repo_root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT HUP INT TERM
real_helm=$(command -v helm)
mkdir -p "$work/bin" "$work/checkout/charts"
cp -R "$repo_root/charts/data-product-controller" "$work/checkout/charts/"

fail() {
	printf '%s\n' "chart signing test failed: $1" >&2
	exit 1
}

# Run the publication code with controlled registry and signer boundaries.
yq '.jobs.publish.steps[] | select(.name == "Package and publish") | .run' \
	"$repo_root/.github/workflows/publish-chart.yaml" >"$work/publish.sh"
cat >"$work/bin/helm" <<'EOF'
#!/bin/sh
set -eu
printf 'helm %s\n' "$*" >>"$CALLS"
case "$1" in
registry) cat >/dev/null ;;
package)
	[ "${PACKAGE_EXIT:-0}" = 0 ] || exit "$PACKAGE_EXIT"
	exec "$REAL_HELM" "$@"
	;;
show) exec "$REAL_HELM" "$@" ;;
push)
	cp "$2" "$PUBLISHED_CHART"
	printf '%s\n' 'Pushed: ghcr.io/devantler-tech/charts/khoist:1.2.3' >&2
	printf '%s\n' "$PUSH_OUTPUT" >&2
	exit "${PUSH_EXIT:-0}"
	;;
*) exit 90 ;;
esac
EOF
cat >"$work/bin/cosign" <<'EOF'
#!/bin/sh
set -eu
printf 'cosign %s\n' "$*" >>"$CALLS"
case "$1" in
login) cat >/dev/null ;;
sign) exit "${SIGN_EXIT:-0}" ;;
verify)
	for artifact do :; done
	case "$artifact" in
	ghcr.io/devantler-tech/khoist:1.2.3)
		if [ "${RETRY_IMAGE:-false}" = true ] && [ ! -e "$RETRY_MARK" ]; then
			touch "$RETRY_MARK"
			exit 1
		fi
		[ "${IMAGE_EXIT:-0}" = 0 ] || exit "$IMAGE_EXIT"
		printf '%s\n' "$IMAGE_EVIDENCE"
		;;
	*) exit "${VERIFY_EXIT:-0}" ;;
	esac
	;;
*) exit 91 ;;
esac
EOF
cat >"$work/bin/sleep" <<'EOF'
#!/bin/sh
exit 0
EOF
chmod +x "$work/bin/helm" "$work/bin/cosign" "$work/bin/sleep"

export PATH="$work/bin:$PATH" CALLS="$work/calls"
export REAL_HELM="$real_helm" PUBLISHED_CHART="$work/published.tgz" RETRY_MARK="$work/retried"
export GITHUB_STEP_SUMMARY="$work/summary"
export GHCR_TOKEN='test-token' GHCR_USER='test-user' RELEASE_TAG='v1.2.3'
export GITHUB_WORKFLOW_REF='devantler-tech/khoist/.github/workflows/publish-chart.yaml@refs/tags/v1.2.3'
export SOURCE_SHA='0123456789abcdef0123456789abcdef01234567'
digest='sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef'
image_digest='sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
image='ghcr.io/devantler-tech/khoist'
artifact="ghcr.io/devantler-tech/charts/khoist@$digest"
verified_image=$(jq -cn --arg digest "$image_digest" '[{critical:{image:{"docker-manifest-digest":$digest}}}]')
export IMAGE_EVIDENCE="$verified_image"
export PUSH_OUTPUT="Digest: $digest"

run_publish() {
	: >"$CALLS"
	: >"$GITHUB_STEP_SUMMARY"
	rm -f "$PUBLISHED_CHART"
	(cd "$work/checkout" && bash "$work/publish.sh") >"$work/output" 2>&1
}

run_publish || fail 'valid publication failed'
grep -Fx "cosign verify --output json --certificate-identity https://github.com/devantler-tech/khoist/.github/workflows/cd.yaml@refs/tags/$RELEASE_TAG --certificate-oidc-issuer https://token.actions.githubusercontent.com --certificate-github-workflow-repository devantler-tech/khoist --certificate-github-workflow-ref refs/tags/$RELEASE_TAG --certificate-github-workflow-sha $SOURCE_SHA $image:1.2.3" "$CALLS" >/dev/null ||
	fail 'packaging must verify the tagged controller image against the exact repository and commit'
packaged_digest=$("$REAL_HELM" show values "$PUBLISHED_CHART" | yq -r '.image.releaseDigest')
[ "$packaged_digest" = "$image_digest" ] || fail 'the packaged release digest must match the verified controller'

assert_images() {
	expected=$1
	shift
	"$REAL_HELM" template release "$PUBLISHED_CHART" "$@" >"$work/rendered.yaml"
	images=$(yq eval-all -N -r '[select(.kind == "Deployment") | .spec.template.spec.containers[].image] | .[]' "$work/rendered.yaml")
	expected_images=$(printf '%s\n%s' "$expected" "$expected")
	[ "$images" = "$expected_images" ] || fail 'rendered deployments do not use the requested image'
}

assert_images "$image@$image_digest"
assert_images "$image:test" --set image.tag=test
assert_images "$image@$digest" --set image.tag=test --set "image.digest=$digest"
assert_images "example.test/controller:1.2.3" --set image.repository=example.test/controller
if ! grep -F "$SOURCE_SHA" "$GITHUB_STEP_SUMMARY" >/dev/null ||
	! grep -F "$image_digest" "$GITHUB_STEP_SUMMARY" >/dev/null ||
	! grep -F "$digest" "$GITHUB_STEP_SUMMARY" >/dev/null; then
	fail 'the successful receipt must bind source, controller digest and chart digest'
fi

grep -Fx "cosign sign --yes $artifact" "$CALLS" >/dev/null ||
	fail 'the digest returned by helm push must be signed'
grep -Fx "cosign verify --certificate-identity https://github.com/$GITHUB_WORKFLOW_REF --certificate-oidc-issuer https://token.actions.githubusercontent.com --certificate-github-workflow-repository devantler-tech/khoist --certificate-github-workflow-ref refs/tags/$RELEASE_TAG --certificate-github-workflow-sha $SOURCE_SHA $artifact" "$CALLS" >/dev/null ||
	fail 'the same digest must be verified against the tagged workflow identity'
tail -n 2 "$CALLS" >"$work/signing-calls"
[ "$(sed -n '1p' "$work/signing-calls")" = "cosign sign --yes $artifact" ] ||
	fail 'signing must follow publication and precede verification'

export RETRY_IMAGE=true
run_publish || fail 'a verified controller image published after the first lookup was rejected'
[ -e "$RETRY_MARK" ] || fail 'the missing image control did not run'
unset RETRY_IMAGE
invalid_image=$(jq -cn '[{critical:{image:{"docker-manifest-digest":"sha256:bad"}}}]')
for evidence in '' '[]' "$invalid_image" \
	"$(jq -cn --arg one "$image_digest" --arg two "$digest" '[($one,$two) | {critical:{image:{"docker-manifest-digest":.}}}]')"; do
	export IMAGE_EVIDENCE="$evidence"
	if run_publish; then fail 'missing, malformed, or ambiguous controller digest was accepted'; fi
	if grep '^helm \(package\|push\) ' "$CALLS" >/dev/null; then fail 'an unverified controller was packaged'; fi
done
export IMAGE_EVIDENCE="$verified_image" IMAGE_EXIT=46
if run_publish; then fail 'controller signature failure was accepted'; fi
if grep '^helm \(package\|push\) ' "$CALLS" >/dev/null; then fail 'failed controller verification reached packaging'; fi
unset IMAGE_EXIT

for output in '' 'Digest: sha256:bad' "Digest: $digest
Digest: $digest"; do
	export PUSH_OUTPUT="$output"
	if run_publish; then fail 'missing, malformed, or ambiguous push digest was accepted'; fi
	if grep '^cosign sign ' "$CALLS" >/dev/null; then fail 'an invalid digest was signed'; fi
done
export PUSH_OUTPUT="Digest: $digest"
export PUSH_EXIT=42
if run_publish; then fail 'failed push was accepted'; fi
if grep '^cosign sign ' "$CALLS" >/dev/null; then fail 'a failed push was signed'; fi
unset PUSH_EXIT
export PACKAGE_EXIT=43
if run_publish; then fail 'failed packaging was accepted'; fi
if grep '^helm push ' "$CALLS" >/dev/null; then fail 'a failed package was published'; fi
unset PACKAGE_EXIT
export SIGN_EXIT=44
if run_publish; then fail 'failed signing was accepted'; fi
if grep "^cosign verify .* $artifact$" "$CALLS" >/dev/null; then fail 'failed signing reached chart verification'; fi
unset SIGN_EXIT
export VERIFY_EXIT=45
if run_publish; then fail 'failed signature verification was accepted'; fi
unset VERIFY_EXIT

printf '%s\n' 'chart signing behavior tests passed'
