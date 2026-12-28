#!/usr/bin/env bash
set -euo pipefail

repo_root=$(cd "$(dirname "$0")/../.." && pwd)
# shellcheck source=tests/source/suite.sh
source "$repo_root/tests/source/suite.sh"

for selected in all lifecycle source replicas contracts sql document graph; do
	SOURCE_TEST_SUITE=$selected source_suite_validate
	observed=()
	for family in lifecycle source replicas contracts sql document graph; do
		if source_suite_includes "$family"; then observed+=("$family"); fi
	done
	if [[ "$selected" == all ]]; then
		[[ "${observed[*]}" == 'lifecycle source replicas contracts sql document graph' ]]
	else
		[[ "${observed[*]}" == "$selected" ]]
	fi
done
unset SOURCE_TEST_SUITE
source_suite_validate
[[ "$source_test_suite" == all ]]

scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
# Invalid configuration must fail before even asking for runtime prerequisites.
# This PATH contains no cluster tools, so a prerequisite failure is distinguishable.
for invalid in '' unknown ALL 'sql document' '../graph'; do
	for entry in "$repo_root/tests/source/run.sh" run.sh; do
		if (cd "$repo_root/tests/source" && SOURCE_TEST_SUITE=$invalid PATH="$scratch" /bin/bash "$entry") >"$scratch/result" 2>&1; then
			echo 'invalid source suite was accepted' >&2
			exit 1
		else
			result=$?
		fi
		[[ "$result" == 2 ]]
		case "$(cat "$scratch/result")" in
		*'unsupported SOURCE_TEST_SUITE'*) ;;
		*)
			cat "$scratch/result" >&2
			exit 1
			;;
		esac
	done
done
echo 'PASS: source suites dispatch once and reject invalid configuration before setup'

# Abort setup while the candidate build is active. The build must overlap setup,
# and cleanup must reap it without changing the cluster setup exit code.
mkdir "$scratch/bin"
cat >"$scratch/bin/helm" <<'EOF'
#!/usr/bin/env bash
echo v3.22.1
EOF
cat >"$scratch/bin/docker" <<'EOF'
#!/usr/bin/env bash
case "$1" in
build)
	trap 'echo stopped >"$SOURCE_TEST_SCRATCH/build-stopped"; exit 143' TERM
	printf '%s\n' "$3" >"$SOURCE_TEST_SCRATCH/build-tag"
	while :; do sleep 0.05; done
	;;
image) exit 1 ;; # The interrupted build produced no image.
*) exit 99 ;;
esac
EOF
cat >"$scratch/bin/ksail" <<'EOF'
#!/usr/bin/env bash
[[ "$1 $2" == 'project init' ]] || exit 99
for ((attempt = 0; attempt < 100; attempt++)); do
	if [[ -s "$SOURCE_TEST_SCRATCH/build-tag" ]]; then exit 42; fi
	sleep 0.05
done
exit 99
EOF
chmod +x "$scratch/bin/helm" "$scratch/bin/docker" "$scratch/bin/ksail"
for prerequisite in kubectl jq yq openssl cosign; do
	ln -s "$scratch/bin/helm" "$scratch/bin/$prerequisite"
done
if SOURCE_TEST_SCRATCH=$scratch PATH="$scratch/bin:$PATH" timeout 15s bash "$repo_root/tests/source/run.sh" >"$scratch/result" 2>&1; then
	echo 'source cluster setup unexpectedly succeeded' >&2
	exit 1
else
	result=$?
fi
if [[ "$result" != 42 || ! -f "$scratch/build-stopped" ||
	$(cat "$scratch/build-tag") != localhost:5055/data-product-controller:dpc-e2e-* ]]; then
	cat "$scratch/result" >&2
	echo 'source setup did not stop its own overlapping build' >&2
	exit 1
fi
echo 'PASS: failed source setup stops its overlapping candidate build and preserves the setup error'
