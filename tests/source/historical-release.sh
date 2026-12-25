#!/usr/bin/env bash
# Pinned identity of the signed v4.0.0 release, as verify-release-artifacts.sh arguments; definitions only.
# shellcheck disable=SC2034 # The sourcing script passes these to the verifier.
historical_release=(
	--profile data-product-controller --tag v4.0.0
	--source-sha 4fbc7d215b3ce30091e74e9909a3ad822e878a05
	--image-digest sha256:cc5bc6b165426daec27e70bbeb90f41a2e30699f99455f8b0733c247fbe57862
	--chart-digest sha256:338521dc3e85774d6fff817a1af073ed1a462ee67e61459bf37f15e9a370ec89
	--publisher-sha ea4df9004d4ab43b6c9af5b0c5f55712f7211328
	--platform linux/amd64
)
