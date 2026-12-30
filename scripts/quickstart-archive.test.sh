#!/usr/bin/env bash
# Run the packaged quickstart as a reader does: check the download, unpack it, query one station.
set -euo pipefail

if [[ $# != 2 || ! -d $1 || ! $2 =~ ^(amd64|arm64)$ ]]; then
	echo 'Usage: quickstart-archive.test.sh <directory with the archive> <amd64|arm64>' >&2
	exit 2
fi

archive=khoist-quickstart-linux-$2.tar.gz
work=$(mktemp -d)
trap 'rm -r -- "$work"' EXIT
mkdir "$work/no-go"
cat >"$work/no-go/go" <<'SH'
#!/usr/bin/env bash
echo 'The prebuilt quickstart must not invoke Go.' >&2
exit 1
SH
chmod +x "$work/no-go/go"

cd "$1"
sha256sum --check "$archive.sha256"
tar -xzf "$archive" -C "$work"
cd "$work"
printf '\n' | PATH="$work/no-go:$PATH" bash ./quickstart.sh --prebuilt | tee output
grep -F 'Published products/harbour-observations' output
grep '^{' output | jq -es 'length == 1 and (.[0].items | length == 1 and
	.[0].station == "nordhavn" and .[0].temperatureCelsius == 16.8 and .[0].salinityPsu == 14.2)'
