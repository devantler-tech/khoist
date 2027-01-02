#!/usr/bin/env bash
# Run the packaged quickstart with the commands from the guide: download, check, unpack, publish, query.
set -euo pipefail

if [[ $# != 2 || ! -d $1 || ! $2 =~ ^(amd64|arm64)$ ]]; then
	echo 'Usage: quickstart-archive.test.sh <directory with the archive> <amd64|arm64>' >&2
	exit 2
fi

arch=$2
root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
guide=$root/website/src/content/docs/start/quickstart.md
QUICKSTART_ARTIFACTS=$(cd -- "$1" && pwd)
QUICKSTART_CURL=$(command -v curl)
QUICKSTART_ARCHIVE=khoist-quickstart-linux-$arch.tar.gz

archive=$QUICKSTART_ARTIFACTS/$QUICKSTART_ARCHIVE
if ! license_entry=$(tar --list --verbose --gzip --file "$archive" --no-recursion -- LICENSE) ||
	[[ $license_entry != -*' LICENSE' || $license_entry == *$'\n'* ]] ||
	! tar -xOzf "$archive" -- LICENSE | cmp -s -- "$root/LICENSE" -; then
	echo 'The quickstart archive must contain the repository LICENSE as a regular file at its root.' >&2
	exit 1
fi

work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
mkdir "$work/stubs" "$work/reader"
awk '
	/^## / { section = $0 }
	/^```bash$/ { code = 1; next }
	/^```$/ { code = 0 }
	code && NF && section == "## Publish and query locally" { print }
' "$guide" >"$work/steps"
QUICKSTART_RELEASE_TAG=$(sed -n 's/^[[:space:]]*release=//p' "$work/steps")
if [[ ! $QUICKSTART_RELEASE_TAG =~ ^v[0-9][0-9A-Za-z.+-]*$ ]]; then
	echo 'The prebuilt quickstart must select one release tag.' >&2
	exit 1
fi
export QUICKSTART_ARTIFACTS QUICKSTART_CURL QUICKSTART_RELEASE_TAG QUICKSTART_ARCHIVE

cat >"$work/stubs/go" <<'SH'
#!/usr/bin/env bash
echo 'The prebuilt quickstart must not invoke Go.' >&2
exit 1
SH
# Give the reader's commands the tested archive. Otherwise a PR could pass with the last release.
cat >"$work/stubs/curl" <<'SH'
#!/usr/bin/env bash
releases=https://github.com/devantler-tech/khoist/releases
archive_url=$releases/download/$QUICKSTART_RELEASE_TAG/$QUICKSTART_ARCHIVE
if [[ $* == *"$releases/"* ]]; then
  if [[ $# != 2 || $1 != -fLO || ($2 != "$archive_url" && $2 != "$archive_url.sha256") ]]; then
    echo 'unexpected quickstart download' >&2
    exit 1
  fi
  exec cp -- "$QUICKSTART_ARTIFACTS/${2##*/}" .
fi
exec "$QUICKSTART_CURL" "$@"
SH
chmod +x "$work/stubs/go" "$work/stubs/curl"
export PATH="$work/stubs:$PATH"

# Run the pasted block in ordinary Bash so its own error handling is exercised.
mkdir "$work/invalid-artifacts" "$work/invalid-reader" "$work/invalid-stubs"
cp -- "$archive" "$work/invalid-artifacts/"
printf '%064d  %s\n' 0 "$QUICKSTART_ARCHIVE" >"$work/invalid-artifacts/$QUICKSTART_ARCHIVE.sha256"
cat >"$work/invalid-stubs/tar" <<'SH'
#!/usr/bin/env bash
: >"$QUICKSTART_EXTRACTION_ATTEMPT"
exit 1
SH
chmod +x "$work/invalid-stubs/tar"

checksum_status=0
(
	cd "$work/invalid-reader"
	export PATH="$work/invalid-stubs:$PATH"
	export QUICKSTART_ARTIFACTS="$work/invalid-artifacts" QUICKSTART_CURL=false
	export QUICKSTART_EXTRACTION_ATTEMPT="$work/extraction-attempt" LC_ALL=C
	bash "$work/steps" </dev/null
) >"$work/invalid-output" 2>&1 || checksum_status=$?
if ((checksum_status != 1)) || [[ -e "$work/extraction-attempt" ]] ||
	! grep -Fxq "$QUICKSTART_ARCHIVE: FAILED" "$work/invalid-output"; then
	cat "$work/invalid-output" >&2
	echo 'The quickstart must stop at a failed checksum before extracting the archive.' >&2
	exit 1
fi

# Exercise both port choices without running the cluster twice on either runner.
registry_port=18982
unset KHOIST_QUICKSTART_REGISTRY_PORT
if [[ $arch == arm64 ]]; then
	registry_port=18983
	export KHOIST_QUICKSTART_REGISTRY_PORT=$registry_port
fi

cd "$work/reader"
printf 'refshaleoen\n\n' | bash -eu "$work/steps" | tee output
grep -F 'Published products/harbour-observations' output
# The consumer prints one JSON envelope for each query.
grep '^{' output | jq -es 'length == 2 and
	(.[0].items | length == 1 and .[0].station == "nordhavn" and
		.[0].temperatureCelsius == 16.8 and .[0].salinityPsu == 14.2) and
	(.[1].items | map(.station) == ["refshaleoen"])'
grep -Fq "Open http://127.0.0.1:$registry_port while this runs." output
