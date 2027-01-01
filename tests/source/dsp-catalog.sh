#!/usr/bin/env bash
set -euo pipefail

# Run the packaged command with networking disabled and local inputs.
repo_root=$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)
image=${1:?provide the locally built controller image}
input_mount="type=bind,src=$repo_root/docs/examples/dsp-catalog,dst=/input,readonly"
evidence=$(mktemp -d)
trap 'rm -rf "$evidence"' EXIT

run_export() {
	docker run --rm --network none --read-only --cap-drop ALL \
		--security-opt no-new-privileges:true --memory 64m --cpus 1 \
		--entrypoint /dsp-catalog "$@"
}

check_missing() {
	local input=$1
	shift
	if run_export --mount "$input_mount" "$image" "$@" \
		>"$evidence/missing.json" 2>"$evidence/missing.log"; then
		echo "DSP exporter accepted a missing $input file" >&2
		exit 1
	fi
	[[ ! -s "$evidence/missing.json" ]]
	grep -Fx -- "--$input: open input: unable to read file" "$evidence/missing.log"
}
check_missing catalog --catalog /missing --bindings /input/bindings.json
check_missing bindings --catalog /input/catalog.json --bindings /missing

run_export --mount "$input_mount" \
	"$image" --catalog /input/catalog.json --bindings /input/bindings.json \
	>"$evidence/catalog.json"
jq -e '
  .["@type"] == "Catalog" and .participantId == "urn:example:provider" and
  (.dataset | length) == 1 and
  .dataset[0]["@id"] == "urn:example:harbour" and
  .dataset[0].hasPolicy[0].assigner == .participantId and
  .dataset[0].distribution[0].accessService["@id"] == .service[0]["@id"] and
  .service[0].endpointURL == "https://connector.example/dsp"
' "$evidence/catalog.json" >/dev/null

if run_export --mount "$input_mount" \
	"$image" --catalog /input/catalog.json --bindings /input/catalog.json \
	>"$evidence/invalid.json" 2>"$evidence/invalid.log"; then
	echo 'DSP exporter accepted an invalid binding document' >&2
	exit 1
fi
[[ ! -s "$evidence/invalid.json" ]]
grep -E '^bindings: ' "$evidence/invalid.log"
echo 'PASS: packaged DSP exporter works offline and fails without partial output'
