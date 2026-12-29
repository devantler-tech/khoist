# Size and monitor the controller

For 1,000 products like these, start a load test with one controller, a
500m CPU request, a two-core limit, 128 MiB of memory requested and a
256 MiB limit. Keep the 30-second observation interval first. Use these
[Helm values](../charts/data-product-controller/values.yaml) as an override.

```yaml
controller:
  replicas: 1
  resources:
    requests:
      cpu: 500m
      memory: 128Mi
    limits:
      cpu: "2"
      memory: 256Mi
```

Also set `apiBackoff.enabled=true` at this size. It keeps the controller calm
while Kubernetes refuses requests. It is off by default and slows recovery
a little. See [the measured difference](#when-kubernetes-refuses-requests).

See the [new measurements](#outages-and-registry-traffic)
before sizing a deployment that serves discovery. The original controller
tests below ran before the shared outage delay and registry changes.

The largest indexed controller process in the original runs peaked at 56.9 MiB.
At 1,000 products the median cold start used 3.65 CPU seconds over
4.36 seconds through settling. The refusal test used 23.85 CPU
seconds over 64.90 seconds with faster polling. Leave room for Go
heap growth, larger objects, concurrent changes and other enabled features.
The tests ran under the machine quota below, without these pod limits.
Validate the override with your own object sizes and API latency before
using it in production. Include registry traffic when sizing the controller.
The registry shares the process in production. This test leaves it off.
Size connectors, product workloads and databases separately.

## What to watch

- Check [readiness and recovery](product-status.md) first. Compare
  `status.observedGeneration` with `metadata.generation`. A stored Ready
  condition can outlive a controller or API outage. With diagnostics on,
  track `khoist_dataproducts` by state on one replica.
- On the controller's metrics endpoint, watch `workqueue_depth` and
  `workqueue_queue_duration_seconds` for `controller="data-product"`.
  Sum depths across priorities on one replica. Waiting for a scheduled
  poll or retry does not add to ready depth. A backlog that keeps growing
  across several poll intervals calls for checking CPU throttling, API
  latency and the number of products sharing the changed dependency.
- Compare `controller_runtime_reconcile_errors_total` with
  `rest_client_requests_total` by HTTP code and method. Check permissions
  for 403 and API capacity for 429 or 5xx. Scheduled polls also increment
  `workqueue_retries_total`. That counter alone cannot identify failures.
- Watch container working set, restarts and CPU use during cold starts
  and large changes. Compare steady state with the high-water mark. Check
  PostgreSQL sessions and query latency on the SQL workload's database
  separately. The controller does not open a database connection.

## Measurements

These are medians of three runs per size and version. Each pair shows
**before / indexed**. The first number uses the controller with the
status and recovery changes from [#918](https://github.com/devantler-tech/khoist/issues/918).
The second adds a reverse index on same-namespace product references.

The shared Linux 6.18.64 x86-64 host reported AMD EPYC 9V74, five visible
processors, a four-core quota and a 16 GiB memory limit. Go was 1.27.5
with `GOMAXPROCS=4`. PostgreSQL was 19.0. Treat small time differences as
noise. These are local measurements with fictional products.

| Products | Trial       |          Visible ms |              CPU ms |    Peak MiB |            HTTP |      Cache rows |
|---------:|-------------|--------------------:|--------------------:|------------:|----------------:|----------------:|
|       10 | Cold        |       478.8 / 415.1 |       420.9 / 301.8 | 51.6 / 47.2 |         43 / 43 |         340 / 6 |
|       10 | Change      |          6.1 / 10.6 |           23.2 / 21 | 51.6 / 47.2 |          9 / 10 |          80 / 8 |
|       10 | Restart     |           405 / 447 |       278.1 / 328.8 | 48.4 / 50.4 |         15 / 15 |         100 / 2 |
|       10 | Source down |   4,814.1 / 4,805.4 |       289.7 / 456.5 | 48.4 / 50.6 |         19 / 19 |          60 / 4 |
|       10 | Source up   |     4,805 / 4,831.8 |       363.4 / 541.4 | 48.4 / 50.8 |         20 / 20 |          60 / 4 |
|       10 | Refusal     | 62,925.6 / 63,244.3 |       853.1 / 1,514 | 48.4 / 51.2 |       271 / 271 |          40 / 0 |
|       10 | Delete      |         11.5 / 11.4 |         11.3 / 13.3 | 48.4 / 51.2 |           0 / 1 |           0 / 2 |
|       10 | One failing |       536.5 / 439.5 |       558.2 / 999.7 | 52.9 / 52.6 |         57 / 57 |         340 / 6 |
|      100 | Cold        |       626.6 / 698.1 |       692.9 / 567.9 | 54.4 / 50.7 |       412 / 399 |     33,000 / 60 |
|      100 | Change      |           6.6 / 4.8 |         26.6 / 16.7 | 54.4 / 50.7 |           9 / 9 |         800 / 8 |
|      100 | Restart     |       442.7 / 485.9 |       348.9 / 332.4 | 54.7 / 50.6 |       141 / 141 |     10,000 / 20 |
|      100 | Source down |   4,849.7 / 5,288.6 |       421.8 / 738.1 | 54.7 / 50.6 |       185 / 188 |      6,000 / 40 |
|      100 | Source up   |   4,790.1 / 4,791.9 |       493.2 / 524.5 | 54.7 / 50.6 |       200 / 201 |      6,000 / 40 |
|      100 | Refusal     | 62,895.9 / 62,890.1 |   2,229.9 / 3,736.9 | 54.7 / 50.6 |   2,557 / 2,557 |         400 / 0 |
|      100 | Delete      |         24.4 / 25.1 |         51.4 / 34.7 | 54.7 / 50.6 |          4 / 10 |      2,622 / 17 |
|      100 | One failing |       638.2 / 872.7 |     922.9 / 1,138.1 | 51.2 / 53.1 |       532 / 547 |     31,400 / 60 |
|    1,000 | Cold        |     8,715 / 4,150.3 |  16,415.8 / 3,647.3 | 56.0 / 51.6 |   4,029 / 4,020 | 3,202,000 / 600 |
|    1,000 | Change      |         13.7 / 11.8 |         87.1 / 25.9 | 56.0 / 51.6 |          10 / 9 |       8,000 / 8 |
|    1,000 | Restart     |     3,347.2 / 1,916 |   5,363.9 / 1,610.7 | 52.9 / 53.4 |   1,401 / 1,401 | 1,000,000 / 200 |
|    1,000 | Source down |   6,087.3 / 5,621.7 |   4,810.2 / 2,466.5 | 55.3 / 53.4 |   1,857 / 1,849 |   600,000 / 400 |
|    1,000 | Source up   |   4,521.6 / 4,776.4 |   3,737.4 / 1,870.1 | 55.3 / 53.4 |   2,019 / 2,001 |   600,000 / 400 |
|    1,000 | Refusal     | 62,840.7 / 62,807.6 | 18,177.2 / 23,851.8 | 55.3 / 53.4 | 25,417 / 25,370 |       4,000 / 0 |
|    1,000 | Delete      |        126.1 / 52.1 |       843.6 / 212.6 | 55.3 / 53.4 |        116 / 74 |     90,097 / 18 |
|    1,000 | One failing |  12,121.8 / 3,143.1 |  24,701.4 / 4,484.2 | 58.9 / 49.7 |   5,748 / 5,433 | 3,224,000 / 600 |

Visible is the first matching observation. CPU is user plus system time
through settling. Peak RSS is the Linux process high-water mark in MiB,
including earlier phases of the same process. Cold start, restart and the
failing inventory each start a new process. HTTP counts all controller API
attempts including failures. Cache rows count objects returned by in-process
list calls, including repeated results. Every controller row has zero
database requests.

### What each trial does

Each ten products include one native SQL, one native graph, one native
document, two hybrid and one Crossplane source. All SQL products share
one Cluster. The remaining four cover a connector, a contract probe with
an input, an independent product and a composed product. Each SQL product
has two consumers. The outputs cover OpenAPI, GraphQL, AsyncAPI, Arrow
Flight and DCAT. The relevant observation and composition gates are on.

- **Cold** starts with no status. Wait for every current generation to be
  Ready. **Change** edits one SQL producer and waits for its new generation
  in both consumers' input status as well as current readiness.
- **Restart** preserves all statuses. Wait for the new manager to read all
  product keys and at least one full pass of external reads. The healthy
  mix needs 14 external GETs per ten products. The restart made no status
  writes in these runs.
- **Source down** removes the shared SQL resource from the API fixture.
  Wait for precisely 30% of products to lose readiness. **Source up**
  restores it and waits for all to recover. These resources have no
  watch. Detection time depends on where the change falls between polls.
- **Refusal** changes an independent product, keeps the watch open and
  returns HTTP 403 to every new request for 60 seconds. Time includes
  that minute. Wait for the new generation and all stored Ready conditions.
  This checks recovery of a rejected write. Other products can retain old
  observations during refusal. The test does not require each dependency
  to have been read again after access returns.
- **Delete** removes 100 products together, or all ten in the smallest
  inventory. Wait for a cache miss for each deleted key and all survivors
  to be Ready. The fixture injects deletion events directly. There are no
  finalizers or client DELETE operations in this measurement.
- **One failing** starts a fresh inventory with one connector Deployment
  permanently absent. Wait for the failed observation and every other
  product to be Ready. Continue counting through at least three failed
  reads of that Deployment.

Cold and change use the default 30-second interval. The other phases use
five seconds to exercise repeated polls and retries. The interval also
caps the per-key exponential retry delay. There is one worker. The queue
coalesces requests by product key. It has no fixed inventory limit.
Those runs used only per-key backoff. A widespread refusal caused many attempts.
The indexed refusal run at 1,000 products had a median of 23,496 rejected
requests. Check permission failures before shortening the poll interval.

### Where work grows

At 1,000 products all three indexed cold starts finished in 3.26 to
4.70 seconds. The earlier runs took 8.10 to 10.32 seconds. Median startup
HTTP attempts barely changed, from 4,029 to 4,020. During refusal, median
CPU time rose from 18.18 to 23.85 seconds. The median was only four cache lists
during that minute and recovery. The index cannot relieve pressure from
failed external requests. The median wait after access returned was
2.81 seconds. Check API traffic and retry counts separately from cache
work. Background polls can also fall inside the short deletion window.

Previously every product event listed the whole cached inventory to find
consumers. With unrelated producer-consumer pairs, mapping one event per
product returned 100, 10,000 and 1,000,000 rows. The reverse index returned
5, 50 and 500. It follows reachable consumers once per traversal when
composition is enabled. A wide graph can still wake many consumers.

The product watch maps both versions of an update. A changed status can
trigger more named reads. Initial product ordering also affects how many
consumers report a waiting state before their producers become Ready.
The index changes lookup work. It leaves external reads, retry policy and
status comparison intact. No accepted status write repeated an unchanged
status in these trials.

### SQL workload

A separate run sends one serial consumer GET to each native SQL handler.
Every handler reads one fictional row through a verified TLS connection to
the same temporary local PostgreSQL database. The test verifies the whole
response. It checks the changes in backend sessions and scans of the test
table. One scan represents one fixed read query here. Setup and statistics
queries are outside the measured workload.

| Products | GETs | Sessions | Scans | Total ms | GET p95 ms | CPU ms | Peak MiB |
|---------:|-----:|---------:|------:|---------:|-----------:|-------:|---------:|
|       10 |    1 |        1 |     1 |     27.6 |       27.6 |   17.3 |     13.2 |
|      100 |   10 |       10 |    10 |    149.2 |       21.0 |   60.7 |     15.6 |
|    1,000 |  100 |      100 |   100 |  1,994.9 |       34.7 |  920.0 |     18.5 |

CPU and peak RSS cover the Go handler test process. PostgreSQL runs
separately. These observations measure one request per handler. They give
no evidence about connection reuse under repeated traffic to one handler.

## Repeat locally

Use Linux with the repository Go toolchain. For SQL, run as a non-root
user with OpenSSL, PostgreSQL 15 or newer including `initdb` and `pg_ctl`
on PATH, and loopback port 5432 free. From the repository root, choose a
new output directory.

```sh
sh scripts/measure-scale.sh all /tmp/khoist-scale
go test -count=1 -run '^TestDependencyRequestBudget$' -v ./internal/controller
```

Use `controller` or `sql` in place of `all` for a single suite. The
[runner](../scripts/measure-scale.sh) saves machine details, individual
logs and tab-separated results. Time fields use microseconds and RSS uses
KiB. Add GET, LIST, WATCH and PUT for total HTTP attempts per row.
Rejected requests and unchanged writes are subsets. The initial watch
can deliver the inventory without a separate LIST. Take each column's
median across runs, computing per-run totals first.

The controller suite uses the repository's loopback HTTP test approach.
It runs the real controller-runtime manager, cache, watch handlers, queue
and named readers against a local API fixture. There is no kubeconfig,
Kubernetes control plane, admission, discovery traffic, API authentication,
leader election, metrics server, registry traffic, diagnostics or running source operator.
The server is outside the measured process. Each repetition staggers
the three independent inventories by two and then twelve seconds. SQL
runs serially. Other host activity can affect timing.

The parent samples about every 10 ms, or 1 ms during the edit. The
`settled_us` column includes at least 200 ms without a change in request
and cache counters. Startup also checks a lower bound on watch work.
This is a settling estimate. Delayed polls can still be queued. CPU
includes measurement overhead. Compare request counts and cache rows
before drawing conclusions from timing. The ordinary test checks counts
without a clock, API server or database.

## Outages and registry traffic

### When Kubernetes refuses requests

Check both access to the API server and the controller's permission to
read products and update status. A stored Ready condition may predate the
outage. Compare generations again after recovery. See [product status](product-status.md)
for the retry schedule.

These follow-up measurements used the same Linux machine and 1,000-product
mix as above. We profiled the manager alone during HTTP 403 responses, with
production logging to a line counter. The existing watch stayed open. A
product generation changed at the start. We measured recovery separately,
through current readiness of that product and at least 1,400 GETs covering
all 1,202 external paths. Peak counts requests in a moving 100 ms window
after access returned. The first three rows are medians of three trials.
The last row is one continuous ten-minute run.

| Build            | Refusal s |  CPU s | Rejected requests | Log lines | Cache rows | Recovery s | Peak |
|------------------|----------:|-------:|------------------:|----------:|-----------:|-----------:|-----:|
| Before the index |        60 | 13.432 |            22,448 |     5,095 |      2,000 |      5.073 |   98 |
| With the index   |        60 | 14.200 |            22,278 |     5,206 |          0 |      5.165 |   94 |
| Shared backoff   |        60 |  0.784 |                34 |         1 |          0 |     14.640 |   33 |
| Shared backoff   |       600 |  8.813 |               289 |         1 |          0 |      8.308 |   34 |

The ten-minute trial averaged 1.47% of a CPU core with profiling enabled.
The controller emitted one message. It made 174 GETs and 115 status PUTs.
On recovery it made 1,401 GETs and one status PUT.

The original 18.18 and 23.85 CPU seconds included recovery. Here the
ranges during refusal overlapped at 12.84–21.33 and 12.91–20.94 seconds.
Neither version sent a new LIST or WATCH during the minute. The fixture
uses a fixed resource mapper. It cannot measure discovery requests on
a real cluster. The profiles showed the cost of many simultaneous retry
schedules. Across six profiles, observed reads took 18–21% of CPU samples,
status updates 18–21%, delayed queue processing 6–9% and error logging
2–3.5%. These are cumulative call stacks and can overlap.

With `api-backoff` off, the controller behaves as in the row *With the index*.
With it on, a single shared delay applies when the reconciliation fails and
an uncached product read confirms the problem. The worker keeps queued keys.
After recovery it spaces starts by at least 5 ms until idle. Slow requests
count as work. This trades some recovery time for a lower peak. In the
one-minute runs, the full pass took 6.66–16.38 seconds after access returned.
Check the queue depth, successful status writes and last watch update.
A closed watch may take longer to reconnect and relist than a refused write.
In a separate 25-second test we closed the loopback listener and the
watch. The worker logged once. After service returned, the first request
arrived in 1.02 seconds and all external paths were read within 7.00 seconds.
The test API keeps no watch history. It returned HTTP 410 on reconnect.
The Kubernetes client retried after its own delay. The changed product,
which had no scheduled poll, received its new status after 56.39 seconds.
A second 25-second disconnection recovered in 39.22 seconds. Both logged once.
If status lags while ordinary reads succeed, check for an expired watch.

For a local profile, build once and run each sample in its own empty
directory. Change `10m` to `1m` for the shorter trials. To compare older
versions, copy just the three test files `outage_scale_test.go`,
`scale_api_test.go` and `scale_worker_test.go` to their controller package.

```sh
out=$(mktemp -d)
GOMAXPROCS=4 go test -c -buildvcs=false -tags=scale -o "$out/outage.test" ./internal/controller
(
  cd "$out" || exit 1
  KHOIST_REFUSAL=10m GOMAXPROCS=4 ./outage.test -test.run '^TestOutageScale$' -test.v -test.timeout=15m
  go tool pprof -top -cum ./outage.test refusal.pprof
)
```

### Export capacity

The DCAT endpoint scans the entire product inventory, even products without
the publication annotation. A 1,000-product cluster therefore exceeds its
256-product limit. Removing annotations will not help. Use paged discovery
for a large inventory. The DSP exporter accepts a bounded offline file.
A trace can succeed on a large cluster when its reachable branch fits.

These are medians of three independent local processes. The first three
rows attempt one export. The other rows total four sequential exports from
**four separate inventories** with 250 distinct products each. These are
separate files, not pages of a single catalogue.

| Products | Export  | Result               | Reads |    Body B | Time ms | Allocated B | Peak KiB |
|----------|---------|----------------------|------:|----------:|--------:|------------:|---------:|
| 1,000    | DCAT    | HTTP 413, error only |    17 |        75 |   4.293 |     788,776 |   29,616 |
| 1,000    | DSP     | Limit error          |     0 |         0 |  43.289 |  13,358,520 |   41,100 |
| 1,000    | Lineage | Incomplete           |   256 |   236,676 |  16.641 |   3,843,040 |   33,192 |
| 4 × 250  | DCAT    | Complete             |    64 | 1,133,166 |  36.563 |  13,357,384 |   36,528 |
| 4 × 250  | DSP     | Complete             |     0 |   531,522 |  64.738 |  17,238,176 |   38,592 |
| 4 × 250  | Lineage | Complete             | 1,000 |   921,128 |  73.661 |  14,927,768 |   37,196 |

DCAT reads pages of 16, then checks one extra product for overflow. We
combined four valid graphs to test a 1,000-dataset DSP input. Reduce the
source to at most 256 datasets before selecting bindings. For lineage,
look for `complete: false` and `product-limit`. Trace a smaller branch.
HTTP 200 alone does not establish completeness.

These are uncompressed response bodies from the actual handlers with a
local reader or the offline DSP encoder. The fictional input tree branches
four ways. Time and cumulative allocations exclude setup and validation.
Peak resident memory includes both. Each process used one CPU. Reversing
products, inputs, outputs and DSP selections produced byte-identical results.
DSP preserves policy rule order.

```sh
GOMAXPROCS=1 go test -run '^$' -bench '^BenchmarkProductExports$' \
  -benchmem -benchtime=1x -count=3 ./internal/dataspace
```

### Registry on a slow phone

Enable [paged discovery](registry-discovery.md) before publishing more than
100 products. An HTTP 413 from the old inventory requires a client that
uses pages. Start with 16 products per page and request gzip. Follow the
returned continuation without changing filters. For a consistent inventory,
use `/api/v2/products`. Interactive search uses validated public metadata
from the existing watch. It can lag. Opening a result always reads its
descriptor again.

The table compares the original registry after the controller index with
the revised registry. Each row is the median of three fresh browser and
server processes. We alternated build order. The Linux host above ran
Chromium 156 and Node 24. Chromium emulated a 390 by 844 touch screen at
double pixel density, fourfold CPU slowdown, 150 ms latency, 1.6 megabits per second
down and 750 kilobits per second up. The Go server and Chromium shared a single CPU (CPU 3) with
`GOMAXPROCS=2` for Go. Other jobs shared the machine quota. Use the byte
and request counts for regression tests. Times vary with host load.

| Products | Build  | Screen ms | Body B | JS KiB | Server MiB | Word ms | Unready ms | Open ms | Last ms | Owner ms | Kind ms |
|---------:|--------|----------:|-------:|-------:|-----------:|--------:|-----------:|--------:|--------:|---------:|--------:|
|       10 | before |      3800 |  95731 |  779.2 |       28.5 |    61.6 |       45.4 |   343.3 |    55.4 |        — |       — |
|       10 | after  |      4261 |  29851 |  789.8 |       29.6 |    66.3 |         59 |   345.6 |    81.1 |     71.3 |    61.8 |
|      100 | before |      5151 | 102991 |  789.5 |       29.9 |    65.2 |       59.6 |   342.5 |       — |        — |       — |
|      100 | after  |      2643 |  30086 |  802.2 |       31.1 |   637.9 |        258 |   357.6 |   461.7 |    476.1 |   573.1 |
|     1000 | before |      5523 | 102991 |  789.6 |       34.9 |    77.2 |       74.2 |   394.5 |       — |        — |       — |
|     1000 | after  |      3894 |  30086 |  802.2 |       39.5 |   615.5 |      393.3 |   293.7 |   542.5 |    538.7 |   335.3 |
|     5000 | before |      4398 | 102991 |  789.5 |       42.8 |    79.5 |       79.8 |   492.5 |       — |        — |       — |
|     5000 | after  |      3573 |  30086 |  802.2 |       62.4 |   817.5 |      290.9 |   343.5 |   473.5 |    452.7 |     382 |

Screen time starts at navigation and ends two animation frames after the
first cards appear. Body bytes include HTML, scripts, styles, settings,
the first discovery page and any icon response observed then. JS is the
live V8 heap after garbage collection at the first screen. It excludes
native browser memory. Server memory is peak RSS through the browser and
API runs, including the test executable and the fictional inventory. The
registry shares the controller process in production. Do not add these two
independent peaks as a prediction of pod usage.

We searched for Harbour, filtered to unready products and opened the first
result. Last is the time to find Estuary, the last entry in the inventory,
after loading up to 48 products. A dash means no result or no such control.
Owner and kind are separate searches for Tidal research and GraphQL.
The old local filter could answer quickly but missed the last entry above
48 products. The new page filters a complete first page locally. Larger
inventories use the server. Word and owner typing include a 200 ms delay
to combine keystrokes. Selections go immediately. A search returns at most
16 entries and makes no live Kubernetes reads. The browser mounts up to
48 cards. Loading the next 32 after the first page now inserts 32 cards
instead of 80.

| Products | Build  | First UI page B | API pages | Full list B | Full list ms | Exact B | Exact ms | Legacy HTTP | Legacy B |
|---------:|--------|----------------:|----------:|------------:|-------------:|--------:|---------:|------------:|---------:|
|       10 | before |           12085 |         1 |       12085 |          9.2 |    1268 |      2.7 |         200 |     5081 |
|       10 | after  |            1110 |         1 |        1110 |          5.6 |     489 |      4.7 |         200 |      847 |
|      100 | before |           19345 |         1 |      119794 |         19.9 |    1268 |      7.1 |         200 |    50431 |
|      100 | after  |            1345 |         1 |        4121 |         25.4 |     489 |      9.9 |         200 |     2996 |
|     1000 | before |           19345 |        10 |     1197988 |        138.6 |    1268 |      1.3 |         413 |      114 |
|     1000 | after  |            1345 |        10 |       40936 |        171.7 |     489 |      5.1 |         413 |      114 |
|     5000 | before |           19345 |        50 |     5990256 |        677.5 |    1268 |      1.9 |         413 |      114 |
|     5000 | after  |            1345 |        50 |      204501 |        372.6 |     489 |      2.3 |         413 |      114 |

The UI page contains at most 16 products. The full list follows native
100-product pages over loopback. Full list time includes HTTP, decompression
and JSON parsing. The exact request reads a single unready product. The
legacy column includes error bodies. These API requests use the same local
server without phone throttling. Its local reader models Kubernetes paging
and exact reads. The real registry validates and encodes the public responses.
Products cycle through the five output protocols. Every seventh product
has an unavailable connector. No publisher endpoints or databases are used.

At 1,000 products, the median initial transfer fell by 71% and a complete
API inventory used 97% fewer bytes. Word search now finds the final product
without paging through the inventory. It takes longer than filtering the
loaded cards. The server used about 4.6 MiB more at peak. On this shared
host, the 10-product screen and the 1,000-product loopback scan were slower.
Test with your own connection and object sizes.

Watch the compressed and decoded sizes separately. Watch process memory
after enabling discovery. It retains a validated projection and searchable
text per product. Keep metadata short. Test your own descriptors near
the [response limits](registry-discovery.md) before increasing the page size.

Run the following on Linux with Node 22 or newer and local Chromium.
Set `CHROMIUM` to its executable if necessary. Choose new output directories.
The browser test uses a disposable profile. The keyboard check copies one
fictional URL in that browser and verifies the returned value.

```sh
go test -count=1 -run 'Test(Search|RegistryTransfer|SharedAPIBackoff|ExportCountsAndOrder)' \
  ./internal/registry ./internal/controller ./internal/dataspace
node scripts/measure-registry.mjs /tmp/khoist-budgets check
node scripts/measure-registry.mjs /tmp/khoist-keys keyboard
node scripts/measure-registry.mjs /tmp/khoist-phone measure
```

The check counts requests, body bytes and mounted rows. It has no performance
deadline. The measurement writes JSON for each run and captures both themes.
For a paired comparison, set `KHOIST_REGISTRY_BASELINE` to a test executable
built from the old registry and use `compare` in place of `measure`. Copy
`internal/registry/registry_scale_test.go` to the old checkout, omit the
`options.Search` assignment and its population loop, and run
`go test -c -buildvcs=false -tags=scale -o /tmp/old.test ./internal/registry`
there. Keep the fixture and query sizes identical.
