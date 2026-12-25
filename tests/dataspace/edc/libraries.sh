#!/usr/bin/env bash
# Sourced by the import runner after deadline.sh. The caller verifies every library afterwards.
: "${edc_work:?}" "${edc_fixture:?}" "${container:?}" "${toolchain:?}" "${build_uid:?}" "${build_gid:?}"

# edc_fetch_libraries fills $edc_work/libraries from Maven Central. Maven already waits and retries
# when it is refused; when that is not enough, it starts again from Google's copy of Maven Central.
# The settings that worked stay in $edc_work/settings.xml for the receipt.
edc_fetch_libraries() {
	local settings
	for settings in settings.xml settings-fallback.xml; do
		rm -rf "$edc_work/libraries" || return 1
		mkdir -m 755 "$edc_work/libraries" || return 1
		cp "$edc_fixture/$settings" "$edc_work/settings.xml" || return 1
		chmod 644 "$edc_work/settings.xml" || return 1
		if edc_resolve; then return 0; fi
		echo "EDC libraries could not be downloaded with $settings" >&2
	done
	return 1
}

# Only this nonroot, resource-bounded phase has network access. No host Maven settings are mounted.
edc_resolve() {
	bounded docker run --platform linux/amd64 --pull never --rm --name "$container" --read-only \
		--cap-drop ALL --security-opt no-new-privileges:true --user "$build_uid:$build_gid" \
		--memory 768m --cpus 1 --pids-limit 128 --tmpfs /tmp:rw,noexec,nosuid,size=256m \
		--env MAVEN_CONFIG=/tmp/maven \
		--env 'MAVEN_OPTS=-Xmx384m -XX:ActiveProcessorCount=1 -XX:-UsePerfData' \
		--mount "type=bind,src=$edc_fixture/pom.xml,dst=/fixture/pom.xml,readonly" \
		--mount "type=bind,src=$edc_work/settings.xml,dst=/fixture/settings.xml,readonly" \
		--mount "type=bind,src=$edc_work/libraries,dst=/libraries" --entrypoint mvn "$toolchain" \
		-B -ntp -C -Duser.home=/tmp/maven -Dmaven.repo.local=/tmp/maven/repository \
		--settings /fixture/settings.xml -f /fixture/pom.xml \
		org.apache.maven.plugins:maven-dependency-plugin:3.9.0:copy-dependencies \
		-DincludeScope=runtime -DoutputDirectory=/libraries
}
