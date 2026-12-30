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
export QUICKSTART_ARTIFACTS QUICKSTART_CURL

# On arm64, the guide asks the reader to write arm64 instead of amd64.
mapfile -t steps < <(awk '
	/^## / { section = $0 }
	/^```bash$/ { code = 1; next }
	/^```$/ { code = 0 }
	code && NF && section == "## Publish and query locally" { print }
' "$guide" | sed "s/amd64/$arch/g")
if [[ ${#steps[@]} != 6 || ${steps[5]} != 'bash khoist-quickstart/quickstart.sh --prebuilt' ]]; then
	echo 'The commands for the downloaded quickstart changed. Check the sequence and expected results.' >&2
	exit 1
fi

work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
mkdir "$work/stubs" "$work/reader"
cat >"$work/stubs/go" <<'SH'
#!/usr/bin/env bash
echo 'The prebuilt quickstart must not invoke Go.' >&2
exit 1
SH
# Give the reader's commands the tested archive. Otherwise a PR could pass with the last release.
cat >"$work/stubs/curl" <<'SH'
#!/usr/bin/env bash
release=https://github.com/devantler-tech/khoist/releases/latest/download/
if [[ $* == "-fLO $release"* ]]; then
	exec cp -- "$QUICKSTART_ARTIFACTS/${2#"$release"}" .
fi
exec "$QUICKSTART_CURL" "$@"
SH
chmod +x "$work/stubs/go" "$work/stubs/curl"
export PATH="$work/stubs:$PATH"

cd "$work/reader"
for step in "${steps[@]:0:5}"; do
	printf '+ %s\n' "$step"
	bash -euc "$step"
done
printf '+ %s\n' "${steps[5]}"
printf 'refshaleoen\n\n' | bash -euc "${steps[5]}" | tee output
grep -F 'Published products/harbour-observations' output
# The consumer prints one JSON envelope for each query.
grep '^{' output | jq -es 'length == 2 and
	(.[0].items | length == 1 and .[0].station == "nordhavn" and
		.[0].temperatureCelsius == 16.8 and .[0].salinityPsu == 14.2) and
	(.[1].items | map(.station) == ["refshaleoen"])'
