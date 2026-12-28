#!/usr/bin/env bash
set -euo pipefail
repo_root=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
# Stop the fixture with the violated cache-publication invariant.
fail() {
	printf 'EDC scanner cache test failed: %s\n' "$1" >&2
	exit 1
}
[[ -f $repo_root/scripts/prepare-edc-scan.sh ]] || fail 'missing fail-closed Maven scanner cache preparation'
hook=$(yq -o=json '.PRE_COMMANDS' "$repo_root/.mega-linter.yml" |
	jq -r '.[] | select(.output_variables == ["MAVEN_HOME"]) | .command')
[[ -n $hook ]] || fail 'scanner cache hook is missing'
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
mkdir -p "$scratch/repo/scripts" "$scratch/repo/tests/dataspace/edc" "$scratch/bin" \
	"$scratch/archive/apache-maven-3.10.0/bin" "$scratch/archive/apache-maven-3.10.0/conf"
cp "$repo_root/scripts/prepare-edc-scan.sh" "$scratch/repo/scripts/"
cp "$repo_root/tests/dataspace/edc/artifacts.sh" "$repo_root/tests/dataspace/edc/trusted.sh" \
	"$scratch/repo/tests/dataspace/edc/"
printf '<project/>\n' >"$scratch/repo/tests/dataspace/edc/pom.xml"
printf 'synthetic runtime artifact\n' >"$scratch/fixture.jar"
printf '%s  fixture.jar\n' "$(sha256sum "$scratch/fixture.jar" | cut -d ' ' -f 1)" \
	>"$scratch/repo/tests/dataspace/edc/dependencies.sha256"

# Only external download/checksum/Maven execution are replaced. Real extraction,
# complete library-lock validation, settings generation, output and cleanup run.
cat >"$scratch/bin/curl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
while (($#)); do
 if [[ $1 == --output ]]; then destination=$2; shift 2
 elif [[ $1 == --max-time ]]; then max_time=$2; shift 2
 elif [[ $1 == https://* ]]; then source_url=$1; shift
 else shift; fi
done
# Only Maven Central and the official Apache archive may supply the pinned distribution.
case ${source_url:-} in
 https://repo.maven.apache.org/maven2/org/apache/maven/apache-maven/3.10.0/apache-maven-3.10.0-bin.tar.gz)
  printf 'central\n' >>"$SCAN_FIXTURE/downloads"
  [[ ${max_time:?} == 45 ]] || exit 9
  case $SCAN_CASE in download | rate_limit | fallback_checksum) exit 22 ;; esac
  ;;
 https://archive.apache.org/dist/maven/maven-3/3.10.0/binaries/apache-maven-3.10.0-bin.tar.gz)
  printf 'archive\n' >>"$SCAN_FIXTURE/downloads"
  # Model a 60-second archive transfer and curl's partial output on timeout.
  if [[ $SCAN_CASE == download ]] || ((${max_time:?} < 60)); then
   printf 'partial archive\n' >"${destination:?}"
   exit 28
  fi
  [[ $max_time == 90 ]] || exit 9
  [[ $SCAN_CASE == rate_limit || $SCAN_CASE == fallback_checksum ]] || exit 9
  ;;
 *) exit 9 ;;
esac
cp "$SCAN_FIXTURE/archive.tar.gz" "${destination:?}"
MOCK
cat >"$scratch/bin/sha512sum" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ $SCAN_CASE != checksum && $SCAN_CASE != fallback_checksum ]] || exit 7
IFS= read -r checksum
[[ $checksum == 908b1501bfb420bf7c8affb855534a9c407fd6099367bfb9f2f2dcb8e9799102bffb84518cde74c679bd76870247c6528683abdd620581bffa90f95d92d175aa\ * ]]
MOCK
cat >"$scratch/bin/mktemp" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
if [[ ${2:-} == /tmp/dpc-edc-scan.* ]]; then
 mkdir "$SCAN_FIXTURE/work"
 printf '%s\n' "$SCAN_FIXTURE/work"
else
 /usr/bin/mktemp "$@"
fi
MOCK
cat >"$scratch/archive/apache-maven-3.10.0/bin/mvn" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
while (($#)); do
 case $1 in
 --settings) settings=$2; shift 2 ;;
 --global-settings) global=$2; shift 2 ;;
 -Dmaven.repo.local=*) repository=${1#*=}; shift ;;
 -Duser.home=*) user_home=${1#*=}; shift ;;
 -Daether.trustedChecksumsSource.summaryFile.basedir=*) trusted=${1#*=}; shift ;;
 -Daether.artifactResolver.postProcessor.trustedChecksums.failIfMissing=true) strict=true; shift ;;
 -DoutputDirectory=*) libraries=${1#*=}; shift ;;
 *) shift ;;
 esac
done
[[ ${settings:?} == "${global:?}" && ${user_home:?} == "$SCAN_FIXTURE/work/home" ]]
# Maven must check every download, its own plugins included, against the stored list.
[[ ${strict:-} == true && ${trusted:?} == "$SCAN_FIXTURE/repo/tests/dataspace/edc/downloads" ]] || exit 8
[[ ${repository:?} == "$SCAN_FIXTURE/work/repository" && -f $settings ]]
grep -F "<localRepository>$repository</localRepository>" "$settings" >/dev/null
# Each source must start clean, and only Maven Central then Google's copy may supply libraries.
[[ -z $(ls -A "${libraries:?}") && -z $(ls -A "$repository") ]] || exit 9
mkdir -p "$repository/org/example"
source=$(sed -n 's#.*<url>\(.*\)</url>.*#\1#p' "$settings")
printf '%s\n' "$source" >>"$SCAN_FIXTURE/sources"
if [[ $source == https://repo.maven.apache.org/maven2 ]]; then
 case $SCAN_CASE in
 central_refused) touch "$libraries/partial.jar"; exit 1 ;;
 central_stalled) touch "$libraries/partial.jar"; exec sleep 30 ;;
 esac
fi
printf '<project/>\n' >"$repository/org/example/fixture.pom"
cp "$SCAN_FIXTURE/fixture.jar" "$libraries/fixture.jar"
[[ $SCAN_CASE != maven ]] || exit 7
if [[ $SCAN_CASE == artifacts ]]; then printf 'unexpected\n' >"$libraries/extra.jar"; fi
MOCK
# Shorten only Maven Central's own 90-second limit, so a stalled download is quick to test.
cat >"$scratch/bin/timeout" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ $1 == -s && $3 == -k ]] || exit 9
limit=$5
if [[ $limit == 90 && $6 == env ]]; then limit=1; fi
exec "$SCAN_REAL_TIMEOUT" -s "$2" -k "$4" "$limit" "${@:6}"
MOCK
SCAN_REAL_TIMEOUT=$(command -v timeout)
export SCAN_REAL_TIMEOUT
chmod +x "$scratch/bin/"* "$scratch/archive/apache-maven-3.10.0/bin/mvn"
tar -czf "$scratch/archive.tar.gz" -C "$scratch/archive" apache-maven-3.10.0
# Execute the actual configured hook, requiring its published Maven path on success.
run_hook() (
	cd "$scratch/repo"
	bash -c 'eval "$1" || exit $?; printf "%s\n" "${MAVEN_HOME:?}"' cache-hook "$hook"
)
central=https://repo.maven.apache.org/maven2
both_sources=$central$'\n'https://maven-central.storage-download.googleapis.com/maven2
for failure in download checksum fallback_checksum maven artifacts; do
	result=0
	: >"$scratch/downloads"
	: >"$scratch/sources"
	SCAN_CASE=$failure SCAN_FIXTURE=$scratch PATH="$scratch/bin:$PATH" \
		run_hook >"$scratch/output" 2>"$scratch/error" || result=$?
	[[ $result != 0 && ! -s $scratch/output && ! -e $scratch/work ]] ||
		fail "$failure must reject partial preparation without advertising or retaining its cache"
	case $failure in
	download | fallback_checksum)
		[[ $(cat "$scratch/downloads") == $'central\narchive' ]] || fail "$failure must try both sources in order"
		;;
	*) [[ $(cat "$scratch/downloads") == central ]] || fail "$failure must stop after the primary download" ;;
	esac
	case $failure in
	maven) [[ $(cat "$scratch/sources") == "$both_sources" ]] || fail 'libraries must be tried from both sources in order' ;;
	artifacts) [[ $(cat "$scratch/sources") == "$central" ]] || fail 'a wrong library must not be replaced from another source' ;;
	*) [[ ! -s $scratch/sources ]] || fail "$failure must stop before resolving libraries" ;;
	esac
done
: >"$scratch/downloads"
SCAN_CASE=success SCAN_FIXTURE=$scratch PATH="$scratch/bin:$PATH" \
	run_hook >"$scratch/output" 2>"$scratch/error" || {
	cat "$scratch/error" >&2
	fail 'complete preparation must succeed'
}
[[ $(cat "$scratch/output") == "$scratch/work/apache-maven-3.10.0" &&
-f $scratch/work/repository/org/example/fixture.pom ]] || fail 'completed cache must be available to the scanner'
[[ $(cat "$scratch/downloads") == central ]] || fail 'primary success must avoid a fallback request'
rm -rf "$scratch/work"
: >"$scratch/downloads"
SCAN_CASE=rate_limit SCAN_FIXTURE=$scratch PATH="$scratch/bin:$PATH" \
	run_hook >"$scratch/output" 2>"$scratch/error" || {
	cat "$scratch/error" >&2
	fail 'the slower official archive must recover a Maven Central HTTP error'
}
[[ $(cat "$scratch/downloads") == $'central\narchive' &&
$(cat "$scratch/output") == "$scratch/work/apache-maven-3.10.0" &&
-f $scratch/work/repository/org/example/fixture.pom ]] || fail 'the fallback must publish the same verified cache'
for interruption in central_refused central_stalled; do
	rm -rf "$scratch/work"
	: >"$scratch/sources"
	SCAN_CASE=$interruption SCAN_FIXTURE=$scratch PATH="$scratch/bin:$PATH" \
		run_hook >"$scratch/output" 2>"$scratch/error" || {
		cat "$scratch/error" >&2
		fail "Google's copy must recover the EDC libraries: $interruption"
	}
	[[ $(cat "$scratch/sources") == "$both_sources" &&
	$(cat "$scratch/output") == "$scratch/work/apache-maven-3.10.0" ]] ||
		fail "the second source must publish the same verified cache: $interruption"
done
printf '%s\n' 'PASS: scanner cache uses an official fallback and publishes only after complete verified preparation'
