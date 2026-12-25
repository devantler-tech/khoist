#!/usr/bin/env bash
# shellcheck disable=SC2034 # The sourced fetch reads these variables.
set -euo pipefail
edc_fixture=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
edc_work=$(mktemp -d)
trap 'rm -rf "$edc_work"' EXIT
container=synthetic toolchain=synthetic build_uid=1000 build_gid=1000
# shellcheck source=tests/dataspace/edc/libraries.sh
source "$edc_fixture/libraries.sh"

# Stand in for the container: refuse the first $refusals sources, leaving a partial file behind.
bounded() {
	[[ $1 == docker && " $* " == *" type=bind,src=$edc_work/settings.xml,dst=/fixture/settings.xml,readonly "* ]] || exit 99
	calls=$((calls + 1))
	[[ -z $(ls -A "$edc_work/libraries") ]] || exit 98
	if ((calls <= refusals)); then
		touch "$edc_work/libraries/partial.jar"
		return 1
	fi
	touch "$edc_work/libraries/complete.jar"
}

# check runs one fetch and compares its result, the sources tried and the settings that were kept.
check() {
	local want_result=$2 want_calls=$3 want_settings=$4 result=0
	refusals=$1 calls=0
	edc_fetch_libraries 2>"$edc_work/log" || result=$?
	[[ $result == "$want_result" && $calls == "$want_calls" ]] || {
		echo "after $refusals refusals: result $result after $calls sources" >&2
		exit 1
	}
	cmp "$edc_work/settings.xml" "$edc_fixture/$want_settings"
}
check 0 0 1 settings.xml
check 1 0 2 settings-fallback.xml
[[ $(ls -A "$edc_work/libraries") == complete.jar ]]
check 2 1 2 settings-fallback.xml
grep -q 'https://repo.maven.apache.org/maven2<' "$edc_fixture/settings.xml"
grep -q 'https://maven-central.storage-download.googleapis.com/maven2<' "$edc_fixture/settings-fallback.xml"
echo 'PASS: a refused Maven Central download starts clean from the second source, and two refusals fail'
