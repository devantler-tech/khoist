#!/bin/sh
set -eu

# Only the disposable fixtures observe their dependencies every five seconds, so
# assertions do not wait for the controller's 30-second default. Refuse a manifest
# without that controller: a slower one would make the zero-read checks meaningless.
rendered=$(yq eval 'with(select(.kind == "Deployment" and .metadata.name == "dpc") |
  .spec.template.spec.containers[] | select(.name == "controller");
  .env += [{"name": "OBSERVATION_INTERVAL", "value": "5s"}]
)' -)
[ "$(printf '%s\n' "$rendered" | grep -c 'name: OBSERVATION_INTERVAL')" = 1 ] || {
	echo 'the fixture interval did not reach exactly one controller' >&2
	exit 1
}
printf '%s\n' "$rendered"
