#!/usr/bin/env bash
# Both JVMs have exited successfully and the internal network is gone.
set -euo pipefail
work=${1:?}
fixture=${2:?}
cd "${3:?}"
wire="$work/wire"
cmp "$work/export.json" "$wire/consumer/catalog.json"
digest=$(sha256sum "$work/export.json" | cut -d ' ' -f 1)
EDC_WIRE_WORK="$work" GOMAXPROCS=2 GOMEMLIMIT=256MiB go test -mod=readonly -count=1 -run '^TestDSPWire$' ./tests/dataspace/edc >&2
jq -en --slurpfile provider "$wire/provider.json" --slurpfile consumer "$wire/consumer.json" \
	--slurpfile agreement "$wire/provider/agreement.json" --slurpfile request "$wire/consumer/transfer-request.json" \
	--slurpfile dsp "$work/schemas.json" --argjson elapsed "$(<"$wire/elapsed-ms")" '
  $provider[0] as $p | $consumer[0] as $c |
  select(([$provider,$consumer,$agreement,$request,$dsp] | all(length == 1)) and
    $p.agreement == "FINALIZED" and $p.state == "COMPLETED" and
    ($p.agreementId | type == "string" and length > 0) and
    $p.agreementId == $c.agreementId and $p.agreementId == $agreement[0].agreement["@id"] and
    $p.agreementId == $request[0].agreementId and
    ($dsp[0].validatedBodySha256 | length) == 11 and $elapsed > 0) |
  ($c | del(.agreementId)) + {binding:$p.binding,provider:{agreement:$p.agreement,state:$p.state},
    dsp:$dsp[0],peerElapsedMs:$elapsed}' >"$work/transfer.json"
jq -se --arg digest "$digest" -f "$fixture/transfer.jq" "$work/transfer.json" >/dev/null
