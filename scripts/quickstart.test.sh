#!/usr/bin/env bash
# Run each Bash command from the guide that starts from source. Each command occupies one line.
# quickstart-archive.test.sh runs the ones for the downloaded example.
set -euo pipefail

guide=website/src/content/docs/start/quickstart.md
mapfile -t steps < <(awk '
	/^## Run the example API from source$/ { source = 1 }
	/^```bash$/ { code = 1; next }
	/^```$/ { code = 0 }
	source && code && NF { print }
' "$guide")
if [[ ${#steps[@]} != 8 || ${steps[7]} != 'bash scripts/quickstart.sh' ||
	${steps[0]} != 'git clone https://github.com/devantler-tech/khoist.git' ||
	${steps[1]} != 'cd khoist' ]]; then
	echo 'The quickstart commands changed. Check the sequence and expected results.' >&2
	exit 1
fi

run_step() {
	printf '+ %s\n' "${steps[$1]}" >&2
	bash -euc "${steps[$1]}"
}

# Use the guide's clone command, but pin its source to the tested checkout.
# Otherwise a PR could pass by running main. Do not retain any Git configuration.
source_dir=$PWD
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
cd "$work"
GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="url.file://$source_dir/.insteadOf" \
	GIT_CONFIG_VALUE_0=https://github.com/devantler-tech/khoist.git run_step 0
cd khoist
[[ $(git rev-parse HEAD) == "$(git -C "$source_dir" rev-parse HEAD)" ]]
# Local runs can also exercise tracked edits before they are committed.
if [[ -z ${GITHUB_ACTIONS:-} ]]; then
	git -C "$source_dir" diff --binary HEAD | git apply --allow-empty
fi

# Stop both go run and its child, also on an assertion failure.
stop_demo() {
	kill -TERM -- "-$demo" 2>/dev/null || true
	wait "$demo" || true
}
printf '+ %s\n' "${steps[2]}"
setsid bash -euc "${steps[2]}" &
demo=$!
trap 'stop_demo; rm -rf -- "$work"' EXIT
for ((i = 0; i < 180; i++)); do
	kill -0 "$demo"
	if curl -fs http://127.0.0.1:18080/healthz >/dev/null; then break; fi
	sleep 1
done
run_step 3 | jq -e '(.items | map(.station) | sort) == ["nordhavn","refshaleoen"]'
north='.items | length == 1 and .[0].station == "nordhavn" and
	.[0].temperatureCelsius == 16.8 and .[0].salinityPsu == 14.2'
run_step 4 | jq -e "$north"
run_step 5 | jq -e '.openapi and .paths["/api/observations"].get'
stop_demo
trap 'rm -rf -- "$work"' EXIT

run_step 6 | grep -F 'Validated 1 product(s)'
output=$(printf 'refshaleoen\n\n' | KHOIST_QUICKSTART_REGISTRY_PORT=18983 run_step 7)
printf '%s\n' "$output"
grep -F 'Published products/harbour-observations. Open http://127.0.0.1:18983 while this runs.' <<<"$output"
# The consumer emits one JSON envelope for each query.
grep '^{' <<<"$output" | jq -es "length == 2 and (.[0] | $north) and
	(.[1].items | map(.station) == [\"refshaleoen\"])"
