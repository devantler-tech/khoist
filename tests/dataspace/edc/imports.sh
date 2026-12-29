#!/usr/bin/env bash
# Keep the locked filesystem mounted once. Each import still starts in a fresh JVM.
: "${edc_work:?}" "${edc_fixture:?}" "${container:?}" "${toolchain:?}" "${repo_root:?}"

edc_import_controls() (
	set -euo pipefail
	local cid
	# shellcheck disable=SC2329 # The trap below calls it.
	cleanup_import() {
		local result=$?
		trap - EXIT INT TERM
		if [[ -s $edc_work/import.cid ]]; then
			cid=$(<"$edc_work/import.cid")
			if [[ ! $cid =~ ^[0-9a-f]{64}$ ]] || ! timeout --kill-after=5 15 docker rm --force "$cid" >/dev/null; then
				result=1
			fi
		fi
		exit "$result"
	}
	trap cleanup_import EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	bounded docker run --detach --platform linux/amd64 --pull never --name "$container" \
		--cidfile "$edc_work/import.cid" --network none --read-only --user 65532:65532 \
		--cap-drop ALL --security-opt no-new-privileges:true --memory 512m --cpus 1 --pids-limit 64 \
		--tmpfs /tmp:rw,noexec,nosuid,size=16m \
		--mount "type=bind,src=$edc_work,dst=/input,readonly" \
		--mount "type=bind,src=$edc_work/libraries,dst=/libraries,readonly" \
		--mount "type=bind,src=$edc_work/classes,dst=/classes,readonly" \
		--mount "type=bind,src=$repo_root/internal/dataspace/testdata/dsp-2025-1-err2,dst=/contexts,readonly" \
		--entrypoint sleep "$toolchain" 420 >/dev/null
	cid=$(<"$edc_work/import.cid")
	import_edc() {
		bounded docker exec "$cid" java -Xmx256m -XX:ActiveProcessorCount=1 -XX:-UsePerfData \
			-XX:TieredStopAtLevel=1 -cp '/classes:/libraries/*' EdcImport \
			"/input/${1##*/}" /contexts "/input/${2##*/}"
	}
	import_edc "$edc_work/export.json" "$edc_work/expected.json" >"$edc_work/receipt.json"
	[[ $(jq -er '.inputSha256' "$edc_work/receipt.json") == $(sha256sum "$edc_work/export.json" | cut -d ' ' -f 1) ]]
	jq -e '.compatibility=="incompatible" and .losses==["typed-distribution-id"] and
	  (.datasets|length)==2 and (.expandedDistributionIds|length)==3' "$edc_work/receipt.json" >/dev/null
	# shellcheck source=tests/dataspace/edc/controls.sh
	source "$edc_fixture/controls.sh"
)
