#!/usr/bin/env bash
set -euo pipefail
# The caller captures the actual enabled controller catalog inside its disposable cluster.
repo_root=$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)
snapshot=${1:?provide the actual controller catalog snapshot}
[[ -f $snapshot && ! -L $snapshot && $(wc -c <"$snapshot") -le 2097152 ]]
edc_fixture="$repo_root/tests/dataspace/edc"
budget=${2:-420}
[[ $budget =~ ^[1-9][0-9]*$ ]] || exit 2
((budget <= 420)) || budget=420
deadline=$((SECONDS + budget))
build_uid=$(id -u)
build_gid=$(id -g)
[[ $build_uid =~ ^[1-9][0-9]*$ && $build_gid =~ ^[0-9]+$ ]] || exit 2
edc_work=$(mktemp -d)
container="dpc-edc-${GITHUB_RUN_ID:-local}-$RANDOM"
toolchain='maven:3.10.0-eclipse-temurin-17@sha256:9323bdf61bb503a869956db0a3bec0d82bf649e3f99e6a585929966f8d42e98d'

# cleanup always removes this fixture container and public scratch files, preserving failure.
cleanup() {
	local result=$? running
	trap - EXIT INT TERM
	if running=$(timeout --signal=TERM --kill-after=5 15 docker ps --all \
		--filter "name=^/$container$" --format '{{.ID}}'); then
		if [[ -n $running ]]; then
			timeout --signal=TERM --kill-after=5 15 docker rm --force "$container" >/dev/null || result=1
		fi
	else
		result=1
	fi
	rm -rf "$edc_work"
	exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# shellcheck source=tests/dataspace/edc/deadline.sh
source "$edc_fixture/deadline.sh"
# shellcheck source=tests/dataspace/edc/libraries.sh
source "$edc_fixture/libraries.sh"
# shellcheck source=tests/source/historical-release.sh
source "$repo_root/tests/source/historical-release.sh"

bounded bash "$edc_fixture/artifacts.test.sh"
bounded bash "$edc_fixture/deadline.test.sh"
bounded bash "$edc_fixture/libraries.test.sh"
bounded bash "$repo_root/scripts/verify-release-artifacts.sh" "${historical_release[@]}" \
	--output-dir "$edc_work/release" --timeout 120
jq -se 'length == 1 and (.[0] | .complete == true and .platform == "linux/amd64" and
  .releaseProfile == "data-product-controller" and
  .imageReference == ("ghcr.io/devantler-tech/data-product-controller@" + .imageDigest) and
  .chartReference == ("ghcr.io/devantler-tech/charts/data-product-controller@" + .chartDigest))' \
	"$edc_work/release/release.json" >/dev/null
released=$(jq -er '.imageReference' "$edc_work/release/release.json")
cp "$snapshot" "$edc_work/catalog.json"
cp "$edc_fixture/bindings.json" "$edc_work/bindings.json"
cp "$edc_fixture/expected.json" "$edc_work/expected.json"
cp "$edc_fixture/buoy.txt" "$edc_work/buoy.txt"
mkdir "$edc_work/classes"
chmod 755 "$edc_work" "$edc_work/classes"
chmod 644 "$edc_work/catalog.json" "$edc_work/bindings.json" "$edc_work/expected.json" "$edc_work/buoy.txt"

bounded docker pull --platform linux/amd64 "$toolchain"
[[ $(bounded docker image inspect "$toolchain" --format '{{.Os}}/{{.Architecture}}') == linux/amd64 ]]
toolchain_id=$(bounded docker image inspect "$toolchain" --format '{{.Id}}')
[[ $toolchain_id =~ ^sha256:[a-f0-9]{64}$ ]]

edc_fetch_libraries
bounded bash "$edc_fixture/artifacts.sh" libraries "$edc_work/libraries" "$edc_fixture/dependencies.sha256"

# Compilation is offline, with locked dependencies read-only and only its output directory writable.
bounded docker run --platform linux/amd64 --pull never --rm --name "$container" --network none \
	--read-only --cap-drop ALL --security-opt no-new-privileges:true --user "$build_uid:$build_gid" \
	--memory 512m --cpus 1 --pids-limit 64 --tmpfs /tmp:rw,noexec,nosuid,size=16m \
	--mount "type=bind,src=$edc_fixture,dst=/fixture,readonly" \
	--mount "type=bind,src=$edc_work/libraries,dst=/libraries,readonly" \
	--mount "type=bind,src=$edc_work/classes,dst=/classes" --entrypoint javac "$toolchain" \
	--release 17 -Xlint:all -Werror -J-Xmx256m -J-XX:ActiveProcessorCount=1 -J-XX:-UsePerfData \
	-cp '/libraries/*' -d /classes /fixture/{EdcImport,EdcProof,Peer,DspHttp,ProofIdentity}.java
bounded bash "$edc_fixture/artifacts.sh" classes "$edc_work/classes" >"$edc_work/classes.sha256"

bounded docker run --platform linux/amd64 --rm --name "$container" --network none --read-only \
	--cap-drop ALL --security-opt no-new-privileges:true --user 65532:65532 --memory 64m --cpus 1 \
	--pids-limit 64 --env DSP_CATALOG_EXPORT_ENABLED=true --entrypoint /dsp-catalog \
	--mount "type=bind,src=$edc_work,dst=/input,readonly" "$released" \
	--catalog /input/catalog.json --bindings /input/bindings.json >"$edc_work/export.json"
chmod 644 "$edc_work/export.json"
jq -e '.dataset[0]["@id"]=="urn:example:edc-harbour"' "$edc_work/export.json" >/dev/null

# Check the complete export in an offline importer before starting either participant.
# shellcheck source=tests/dataspace/edc/imports.sh
source "$edc_fixture/imports.sh"
edc_import_controls
input_digest=$(jq -er '.inputSha256' "$edc_work/receipt.json")
# shellcheck source=tests/dataspace/edc/peers.sh
source "$edc_fixture/peers.sh"
edc_peers wire
bounded bash "$edc_fixture/verify-wire.sh" "$edc_work" "$edc_fixture" "$repo_root"

# Recheck complete artifact evidence before emitting the one bounded public receipt.
bounded bash "$edc_fixture/artifacts.sh" libraries "$edc_work/libraries" "$edc_fixture/dependencies.sha256"
bounded bash "$edc_fixture/artifacts.sh" classes "$edc_work/classes" >"$edc_work/classes-after.sha256"
bounded cmp "$edc_work/classes.sha256" "$edc_work/classes-after.sha256"
bounded bash "$edc_fixture/receipt.sh" "$edc_work" "$edc_fixture" "$toolchain" "$toolchain_id" \
	>"$edc_work/final-receipt.json"
bounded cat "$edc_work/final-receipt.json"
echo 'PASS: EDC imported the unchanged signed export, negotiated Buoy, verified the pull and denied unauthorized requests'
