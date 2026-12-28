#!/usr/bin/env bash
# Shared host commands of every real-provider acceptance; sourced before any fixture is created.
for command in ksail docker kubectl helm jq yq openssl timeout curl cosign; do
	command -v "$command" >/dev/null || {
		echo "missing prerequisite: $command" >&2
		exit 1
	}
done
