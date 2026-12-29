# Diagnose a data product

Read the product in its namespace. Use the condition's `reason` and `message` to
choose the next step. These commands use the fictional Harbour product.

```bash
kubectl -n products get dataproduct harbour-observations -o yaml
kubectl -n products describe dataproduct harbour-observations
```

Check `metadata.deletionTimestamp` first. Compare each condition's
`observedGeneration` with `metadata.generation`. A successful observation of an
older spec cannot confirm the current spec. Transition time tells you when the
condition changed state. It is not a heartbeat. Repeated polls can leave it
unchanged and clocks can disagree.

| Observation                                   | Meaning and action                                                                                                 |
|-----------------------------------------------|--------------------------------------------------------------------------------------------------------------------|
| Object missing                                | Check the namespace and name. Confirm the publisher still intends to publish it.                                   |
| Deletion in progress or `ProductDeleting`     | Stop using the product. A finalizer can retain the object. Check its owner if deletion stalls.                     |
| Condition absent or `Unknown`                 | No conclusive observation. Check whether the capability applies, then check controller health and access.          |
| Generation mismatch                           | The result is stale. Wait for reconciliation. If it persists, check controller logs and status update permissions. |
| Current `Ready=False`                         | Follow the failing condition below. A disabled check on a declared capability also blocks readiness.               |
| Current `Ready=True` with `DependenciesReady` | The declared dependencies passed their metadata checks. Test the actual query with your own approved client.       |

The portable descriptor uses `unobserved`, `stale`, `disabled`, `not-ready` and
`ready`. An undeclared capability is `not-applicable`. Deletion overrides
aggregate success. Look at the Kubernetes conditions for the specific reason.

## Find the blocking condition

The first blocker sets aggregate `Ready`. Read all applicable conditions because
more than one dependency can fail. The controller refreshes these observations
independently, then publishes them in one status update.

1. Check `SourceReady` for [typed engines](engine-providers.md). Check [Crossplane](provisioned-sources.md) on aggregate `Ready` by default. Enabling diagnostics also reports its independent condition. Restore the resource and its publication through their owners. A metadata check cannot authenticate to a database or confirm a table exists.
2. Check [inputs and lineage](composition.md). With composition off, plain inputs use aggregate readiness. With it on, inspect `CompositionReady` and each entry in `status.inputs`. Resolve missing or stale producers first.
3. Check [ConnectorReady](connector-readiness.md). Inspect the selected Deployment's current generation and full rollout.
4. Check [ContractsReady](contract-readiness.md). Repair the first failing output and its probe, then check the next observation for other failures.

Removing a declaration removes its condition on the next successful update.
It does not delete the external resource. Never put passwords, signed URLs,
database errors or records in product metadata, events or support requests.

## Check recovery

If many products lag together, check [controller capacity and queue
metrics](controller-scale.md) before changing the poll interval.

Product changes enqueue their consumers. Products with inputs, a source, a
connector or checks also poll every 30 seconds by default. This includes plain
inputs if a watch notification is lost. Set the controller process variable
`OBSERVATION_INTERVAL` from `1s` through `30s` to change the interval.

Each observation uses a bounded read budget. A failed dependency read can
withdraw readiness. For an isolated API error, the queue
backs off from 250 milliseconds, doubling up to the poll interval. At the
default, seven faster retries precede regular 30-second retries. Success clears
the failure count. New watch events can trigger earlier checks.

The `api-backoff` OpenFeature flag makes the whole controller slow down when
Kubernetes refuses every request. It is off by default. Set
`apiBackoff.enabled=true` in Helm or `API_BACKOFF_ENABLED=true` for the
controller process and restart it. Without it, every product keeps its own
retry schedule.

With the flag on, the controller checks an access, transport or server error
with a direct read of the same product. If that read fails too, it logs one
message about Kubernetes access and slows the whole worker. It waits 250 ms, then 500 ms,
1 s, 2 s, 4 s and finally 5 s between attempts. These waits also apply to new
watch events. A readable product or a successful status write ends this
pause. Recovery starts at most 200 reconciliations per second until the
worker is idle for a second. Each reconciliation can make several requests.
Check the API endpoint and the service account's read and status permissions.

If the controller is stopped or Kubernetes refuses status updates, the last
stored observation remains visible. Check controller health and API access
before trusting it. Restore the service or permissions. A new reconciliation
reads the latest version after a conflict or restart. It skips an unchanged
status, including a write that succeeded before its reply was lost.

Request failures belong to the separate [SQL](sql-product.md),
[HTTP](http-source.md) or [composed](composed-product.md) workload. Check its
own response and logs. A failed request needs a new request after repair.
There is no background replay of product records.

## Enable events and counts

The `readiness-diagnostics` OpenFeature flag is off by default. This keeps
event access an operator decision. Edit the namespace and controller service
account in the [example Role and binding](examples/readiness-events-rbac.yaml).
Grant event creation and patch access in each intended product namespace.
Enable `readinessDiagnostics.enabled=true` in Helm or set the controller
environment variable `READINESS_DIAGNOSTICS_ENABLED=true` and restart it.

On an acknowledged status change, the controller sends a warning for a failure
and a normal event for recovery. A shared reason appears once per update.
Delivery is best effort. A lost acknowledgement or denied event write can leave
a gap. Use the stored conditions as the source of truth.

Scrape the controller's existing `/metrics` endpoint on port 8080 by default.
`khoist_dataproducts{state="ready"}` counts current successes in that replica's
cache. Other states are `unobserved`, `stale`, `not_ready` (including disabled
checks) and `deleting`. Allow time for the watch to catch up after a write or
restart. Each replica sees the same products. Do not sum replicas.

To stop diagnostics, disable the flag and restart the controller. Remove the
event Role and binding if they are no longer needed. Existing events expire
under the cluster's retention policy.
