#!/usr/bin/env bash
# Run the two independent EDC participants under the importer's existing deadline.
: "${edc_work:?}" "${container:?}" "${toolchain:?}" "${repo_root:?}" "${input_digest:?}"

edc_peers() (
	set -euo pipefail
	local run="$edc_work/${1:?}" network="" started id role status consumer
	local name="$container-peers-$RANDOM"
	started=$(date +%s%3N)
	mkdir -m 700 "$run"
	# Docker maps uid 65532 differently in rootless mode. The parent stays private.
	mkdir -m 733 "$run/provider" "$run/consumer"

	# shellcheck disable=SC2329 # The trap below calls it.
	cleanup_peers() {
		local result=$?
		trap - EXIT INT TERM
		for role in consumer provider; do
			if [[ -s $run/$role.cid ]]; then
				id=$(<"$run/$role.cid")
				if [[ ! $id =~ ^[0-9a-f]{64}$ ]] || ! timeout --kill-after=5 15 docker rm --force "$id" >/dev/null; then
					result=1
				fi
			fi
		done
		if [[ -n $network ]]; then
			timeout --kill-after=5 15 docker network rm "$network" >/dev/null || result=1
		fi
		if ((result == 0)); then
			echo "$(($(date +%s%3N) - started))" >"$run/elapsed-ms"
		fi
		exit "$result"
	}
	trap cleanup_peers EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	network=$(bounded docker network create --driver bridge --internal "$name")
	[[ $(bounded docker network inspect "$network" --format '{{.Internal}}') == true ]]

	local -a common=(--platform linux/amd64 --pull never --network "$network" --read-only --user 65532:65532
		--cap-drop ALL --security-opt no-new-privileges:true --memory 512m --cpus 1 --pids-limit 64
		--tmpfs "/tmp:rw,noexec,nosuid,size=16m"
		--mount "type=bind,src=$edc_work/libraries,dst=/libraries,readonly"
		--mount "type=bind,src=$edc_work/classes,dst=/classes,readonly"
		--mount "type=bind,src=$edc_work/expected.json,dst=/input/expected.json,readonly"
		--mount "type=bind,src=$repo_root/internal/dataspace/testdata/dsp-2025-1-err2,dst=/contexts,readonly"
		--entrypoint java "$toolchain" -Xmx256m -XX:ActiveProcessorCount=1 -XX:-UsePerfData
		-XX:TieredStopAtLevel=1 -Dsun.net.httpserver.maxReqTime=5 -Dsun.net.httpserver.maxRspTime=5
		-Dhttp.keepAlive=false -Djdk.httpserver.maxConnections=8 -Dsun.net.httpserver.maxReqHeaders=16
		-Dsun.net.httpserver.maxReqHeaderSize=8192 -cp '/classes:/libraries/*' EdcProof)
	local -a args=(/input/export.json /contexts /input/expected.json /input/buoy.txt "$input_digest")
	# Finish container creation before the provider starts its protocol timers.
	consumer=$(bounded docker create --interactive --cidfile "$run/consumer.cid" --network-alias consumer \
		--mount "type=bind,src=$run/consumer,dst=/wire" \
		"${common[@]}" consumer "${args[@]}")
	bounded docker run --detach --cidfile "$run/provider.cid" --network-alias provider \
		--mount "type=bind,src=$run/provider,dst=/wire" \
		--mount "type=bind,src=$edc_work/export.json,dst=/input/export.json,readonly" \
		--mount "type=bind,src=$edc_work/buoy.txt,dst=/input/buoy.txt,readonly" \
		"${common[@]}" provider "${args[@]}" >/dev/null
	id=$(<"$run/provider.cid")

	# The one-time consumer credentials travel from provider tmpfs to stdin only.
	bounded docker exec "$id" bash -eu -c '
		until [[ -s /tmp/edc-consumer.bin ]]; do sleep 0.1; done
		cat /tmp/edc-consumer.bin' |
		bounded docker start --interactive --attach "$consumer" >"$run/consumer.json"
	status=$(bounded docker wait "$consumer" "$id")
	[[ $status == $'0\n0' ]]
	bounded docker logs "$id" >"$run/provider.json"
)
