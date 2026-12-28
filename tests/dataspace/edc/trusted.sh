#!/usr/bin/env bash
# Sourced by the import runner and the scanner preparation.
# With these options Maven compares every file it downloads, its own plugins included, with
# downloads/checksums.sha256 before using it. A changed or unlisted file stops the download, so it
# does not matter which source delivered it.

# edc_trust sets edc_trusted_options for the folder that holds checksums.sha256.
edc_trust() {
	local source=aether.trustedChecksumsSource.summaryFile
	local check=aether.artifactResolver.postProcessor.trustedChecksums
	# shellcheck disable=SC2034 # The sourcing scripts pass these options to Maven.
	edc_trusted_options=(
		"-D$source=true" "-D$source.basedir=$1" "-D$source.originAware=false"
		"-D$check=true" "-D$check.checksumAlgorithms=SHA-256" "-D$check.failIfMissing=true"
	)
}
