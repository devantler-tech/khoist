#!/usr/bin/env bash
# Run the packaged quickstart with the commands from the guide: download, check, unpack, publish, query.
set -euo pipefail

if [[ $# != 2 || ! -d $1 || ! $2 =~ ^(amd64|arm64)$ ]]; then
	echo 'Usage: quickstart-archive.test.sh <directory with the archive> <amd64|arm64>' >&2
	exit 2
fi

arch=$2
guide=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)/website/src/content/docs/start/quickstart.md
QUICKSTART_ARTIFACTS=$(cd -- "$1" && pwd)
QUICKSTART_CURL=$(command -v curl)
QUICKSTART_RELEASE_TAG=v0.0.0-ci
QUICKSTART_ARCHIVE=khoist-quickstart-linux-$arch.tar.gz
export QUICKSTART_ARTIFACTS QUICKSTART_CURL QUICKSTART_RELEASE_TAG QUICKSTART_ARCHIVE

work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
mkdir "$work/stubs" "$work/reader"
# On arm64, the guide asks the reader to change the archive name.
awk '
	/^## / { section = $0 }
	/^```bash$/ { code = 1; next }
	/^```$/ { code = 0 }
	code && NF && section == "## Publish and query locally" { print }
' "$guide" | sed "s/khoist-quickstart-linux-amd64/khoist-quickstart-linux-$arch/" >"$work/steps"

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

# Exercise both port choices without running the cluster twice on either runner.
registry_port=18982
unset KHOIST_QUICKSTART_REGISTRY_PORT
if [[ $arch == arm64 ]]; then
	registry_port=18983
	export KHOIST_QUICKSTART_REGISTRY_PORT=$registry_port
fi

cd "$work/reader"
printf '%s\nrefshaleoen\n\n' "$QUICKSTART_RELEASE_TAG" | bash -eu "$work/steps" | tee output
grep -F 'Published products/harbour-observations' output
# The consumer prints one JSON envelope for each query.
grep '^{' output | jq -es 'length == 2 and
	(.[0].items | length == 1 and .[0].station == "nordhavn" and
		.[0].temperatureCelsius == 16.8 and .[0].salinityPsu == 14.2) and
	(.[1].items | map(.station) == ["refshaleoen"])'
grep -Fq "Open http://127.0.0.1:$registry_port while this runs." output
