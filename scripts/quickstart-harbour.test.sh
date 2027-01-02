#!/usr/bin/env bash
# Exercise the same source publication on Linux and Apple Silicon.
set -euo pipefail

work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
if ! output=$(printf 'refshaleoen\n\n' |
	TMPDIR="$work" KHOIST_QUICKSTART_REGISTRY_PORT=18983 bash scripts/quickstart.sh); then
	printf '%s\n' "$output" >&2
	exit 1
fi
printf '%s\n' "$output"
grep -F 'Published products/harbour-observations. Open http://127.0.0.1:18983 while this runs.' <<<"$output"
# The consumer emits one JSON envelope for each query.
grep '^{' <<<"$output" | jq -es 'length == 2 and
	(.[0].items | length == 1 and .[0].station == "nordhavn" and
	.[0].temperatureCelsius == 16.8 and .[0].salinityPsu == 14.2) and
	(.[1].items | map(.station) == ["refshaleoen"])'

shopt -s nullglob dotglob
leftovers=("$work"/*)
if ((${#leftovers[@]} > 0)); then
	echo 'The Harbour quickstart left files in its temporary directory.' >&2
	exit 1
fi
if curl --silent --noproxy '*' --max-time 2 --output /dev/null http://127.0.0.1:18983; then
	echo 'The Harbour registry was still reachable after the quickstart exited.' >&2
	exit 1
fi
