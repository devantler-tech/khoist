#!/bin/sh
set -eu

# Only the disposable fixtures observe their dependencies every five seconds, so
# assertions do not wait for the controller's 30-second default.
yq eval 'with(select(.kind == "Deployment" and .metadata.name == "dpc");
  .spec.template.spec.containers[0].env += [{"name": "OBSERVATION_INTERVAL", "value": "5s"}]
)' -
