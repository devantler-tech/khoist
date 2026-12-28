#!/usr/bin/env bash
# shellcheck disable=SC2034 # The sourced fetch reads these variables.
set -euo pipefail
edc_fixture=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
edc_work=$(mktemp -d)
trap 'rm -rf "$edc_work"' EXIT
container=synthetic toolchain=synthetic build_uid=1000 build_gid=1000
deadline=$((SECONDS + 60))
edc_source_limit=1
# shellcheck source=tests/dataspace/edc/deadline.sh
source "$edc_fixture/deadline.sh"
# shellcheck source=tests/dataspace/edc/libraries.sh
source "$edc_fixture/libraries.sh"

# Only Docker is replaced; the shared deadline and the limit for each source are real.
# The first $EDC_TEST_FAILURES sources refuse or stall, leaving a partial file behind.
mkdir "$edc_work/bin"
cat >"$edc_work/bin/docker" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
if [[ $1 == rm ]]; then
	[[ $* == 'rm --force created-id' ]] || exit 99
	echo removed >>"$EDC_TEST_WORK/calls"
	exit 0
fi
# The first look after a removal still finds the container.
if [[ $1 == ps ]]; then
	[[ $* == *' --filter id=created-id' ]] || exit 95
	[[ $(tail -n 1 "$EDC_TEST_WORK/calls") == removed ]] && echo created-id
	echo looked >>"$EDC_TEST_WORK/calls"
	exit 0
fi
[[ $1 == run && " $* " == *" type=bind,src=$EDC_TEST_WORK/settings.xml,dst=/fixture/settings.xml,readonly "* ]] || exit 99
[[ " $* " == *' -Daether.artifactResolver.postProcessor.trustedChecksums.failIfMissing=true '* ]] || exit 97
[[ " $* " == *" --cidfile $EDC_TEST_WORK/container-id "* && ! -e $EDC_TEST_WORK/container-id ]] || exit 96
[[ -z $(ls -A "$EDC_TEST_WORK/libraries") ]] || exit 98
if [[ " $* " == *' -Daether.artifactResolver.postProcessor.trustedChecksums.record=true '* ]]; then
	# Recording needs a folder of its own that Maven can write to.
	[[ " $* " == *" type=bind,src=$EDC_TEST_WORK/recorded,dst=/downloads "* ]] || exit 94
	echo record >>"$EDC_TEST_WORK/calls"
	grep -v '/parsson-' "$EDC_TEST_FIXTURE/downloads/checksums.sha256" >"$EDC_TEST_WORK/recorded/checksums.sha256"
	echo 'new-pom  org/example/new/1/new-1.pom' >>"$EDC_TEST_WORK/recorded/checksums.sha256"
	echo new >"$EDC_TEST_WORK/libraries/new-1.jar"
	exit 0
fi
[[ " $* " == *" type=bind,src=$EDC_TEST_FIXTURE/downloads,dst=/downloads,readonly "* ]] || exit 93
echo run >>"$EDC_TEST_WORK/calls"
if (($(grep -c '^run$' "$EDC_TEST_WORK/calls") <= EDC_TEST_FAILURES)); then
	touch "$EDC_TEST_WORK/libraries/partial.jar"
	# A name that is already taken: no container was created, so none may be removed.
	[[ $EDC_TEST_KIND == taken ]] && exit 125
	echo created-id >"$EDC_TEST_WORK/container-id"
	[[ $EDC_TEST_KIND == refuse ]] && exit 1
	if [[ $EDC_TEST_KIND == unlisted ]]; then
		echo '[ERROR] Missing from summaryFile trusted checksum(s) [SHA-256] for artifact org.example:new:pom:1'
		exit 1
	fi
	exec sleep 30
fi
# The second source may take longer than Maven Central's limit.
[[ $EDC_TEST_KIND == slow ]] && sleep 3
touch "$EDC_TEST_WORK/libraries/complete.jar"
MOCK
chmod +x "$edc_work/bin/docker"
PATH="$edc_work/bin:$PATH"
export EDC_TEST_WORK=$edc_work EDC_TEST_FIXTURE=$edc_fixture EDC_TEST_FAILURES EDC_TEST_KIND

# check runs one fetch and compares its result, the Docker calls and the settings that were kept.
check() {
	local want_result=$3 want_calls=$4 want_settings=$5 result=0
	EDC_TEST_KIND=$1 EDC_TEST_FAILURES=$2
	: >"$edc_work/calls"
	edc_fetch_libraries 2>"$edc_work/log" || result=$?
	[[ $result == "$want_result" && $(tr '\n' ' ' <"$edc_work/calls") == "$want_calls " ]] || {
		echo "$EDC_TEST_KIND $EDC_TEST_FAILURES: result $result after $(tr '\n' ' ' <"$edc_work/calls")" >&2
		cat "$edc_work/log" >&2
		exit 1
	}
	cmp "$edc_work/settings.xml" "$edc_fixture/$want_settings"
}
check refuse 0 0 'run' settings.xml
for kind in refuse slow; do
	check "$kind" 1 0 'run removed looked looked run' settings-fallback.xml
	[[ $(ls -A "$edc_work/libraries") == complete.jar ]]
done
check refuse 2 1 'run removed looked looked run removed looked looked' settings-fallback.xml
check taken 1 0 'run run' settings-fallback.xml
# A library without a checksum still fails, and the log says what to change in both lists.
check unlisted 2 1 'run removed looked looked run removed looked looked record' settings-fallback.xml
grep -q '^downloads/checksums.sha256 + new-pom  org/example/new/1/new-1.pom$' "$edc_work/log"
grep -q '^downloads/checksums.sha256 - [0-9a-f]*  org/eclipse/parsson/parsson/.*[.]jar$' "$edc_work/log"
grep -q '^dependencies.sha256 + [0-9a-f]*  new-1.jar$' "$edc_work/log"
grep -q '^dependencies.sha256 - [0-9a-f]*  parsson-.*[.]jar$' "$edc_work/log"
if grep -q '/xz/' "$edc_work/log"; then
	echo 'an unchanged checksum was listed' >&2
	exit 1
fi
grep -q 'https://repo.maven.apache.org/maven2<' "$edc_fixture/settings.xml"
grep -q 'https://maven-central.storage-download.googleapis.com/maven2<' "$edc_fixture/settings-fallback.xml"
echo 'PASS: a refused or stalled Maven Central download starts clean from the second source, two failures fail, and a library without a checksum is listed'
