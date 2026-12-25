#!/usr/bin/env bash
# Sourced by the import runner after deadline.sh. The caller verifies every library afterwards.
: "${edc_work:?}" "${edc_fixture:?}" "${container:?}" "${toolchain:?}" "${build_uid:?}" "${build_gid:?}" "${deadline:?}"

# shellcheck source=tests/dataspace/edc/trusted.sh
source "$edc_fixture/trusted.sh"

# This normally takes a few seconds. Maven Central's limit leaves time for the second source, which
# may use what remains of the shared deadline.
edc_source_limit=${edc_source_limit:-90}

# edc_fetch_libraries fills $edc_work/libraries from Maven Central. When that is refused, or takes
# longer than its limit, it starts again from Google's copy of Maven Central.
# The settings that worked stay in $edc_work/settings.xml for the receipt.
edc_fetch_libraries() {
	local settings limit=$edc_source_limit
	for settings in settings.xml settings-fallback.xml; do
		rm -rf "$edc_work/libraries" "$edc_work/container-id" || return 1
		mkdir -m 755 "$edc_work/libraries" || return 1
		cp "$edc_fixture/$settings" "$edc_work/settings.xml" || return 1
		chmod 644 "$edc_work/settings.xml" || return 1
		if edc_resolve "$limit"; then return 0; fi
		echo "EDC libraries could not be downloaded with $settings" >&2
		# A killed client can leave its container running, which would still hold the name. Remove
		# only the container this attempt created, never another one with the same name.
		if [[ -s $edc_work/container-id ]]; then edc_remove "$(cat "$edc_work/container-id")"; fi
		limit=$((deadline - SECONDS))
	done
	return 1
}

# edc_remove returns once the container is gone: Docker can still hold the name while it removes it.
edc_remove() {
	bounded docker rm --force "$1" >/dev/null 2>&1 || true
	while [[ -n $(bounded docker ps --all --quiet --filter "id=$1") ]]; do
		bounded sleep 1 || return 0
	done
}

# Only this nonroot, resource-bounded phase has network access. No host Maven settings are mounted.
edc_resolve() {
	edc_trust /downloads
	bounded timeout --signal=TERM --kill-after=5 "$1" \
		docker run --platform linux/amd64 --pull never --rm --name "$container" --read-only \
		--cidfile "$edc_work/container-id" \
		--cap-drop ALL --security-opt no-new-privileges:true --user "$build_uid:$build_gid" \
		--memory 768m --cpus 1 --pids-limit 128 --tmpfs /tmp:rw,noexec,nosuid,size=256m \
		--env MAVEN_CONFIG=/tmp/maven \
		--env 'MAVEN_OPTS=-Xmx384m -XX:ActiveProcessorCount=1 -XX:-UsePerfData' \
		--mount "type=bind,src=$edc_fixture/pom.xml,dst=/fixture/pom.xml,readonly" \
		--mount "type=bind,src=$edc_work/settings.xml,dst=/fixture/settings.xml,readonly" \
		--mount "type=bind,src=$edc_fixture/downloads,dst=/downloads,readonly" \
		--mount "type=bind,src=$edc_work/libraries,dst=/libraries" --entrypoint mvn "$toolchain" \
		-B -ntp -C -Duser.home=/tmp/maven -Dmaven.repo.local=/tmp/maven/repository \
		--settings /fixture/settings.xml -f /fixture/pom.xml "${edc_trusted_options[@]}" \
		org.apache.maven.plugins:maven-dependency-plugin:3.9.0:copy-dependencies \
		-DincludeScope=runtime -DoutputDirectory=/libraries
}
