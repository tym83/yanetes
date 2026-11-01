# Paired control-plane benchmark

[Русская версия](BENCHMARK.ru.md)

The comparison measures the complete control-plane configurations, including
their different controllers, defaults and object representations. It does not
isolate the performance of C++ versus Go or YDB versus etcd.

## Stand and scope

Both control-plane VMs have 4 vCPU and 8 GiB of guest memory, with the AMD
EPYC-Genoa CPU model. They run on different workshop hosts. Each external
storage container has an 8-CPU limit, a 16-GiB memory limit and a 100-GiB
replicated DRBD volume. The actual image digests, requests, limits and placement
are saved in `yanetes-benchmark-environment.json` with the user-facing report.

The upstream side runs kube-apiserver, kube-controller-manager and kube-scheduler
v1.37.1 with etcd 3.6.4. The Яnetes side runs yapi, nanny and the standard
yplanner profile with local-ydb. Extra namespace services and the optional
ranking scheduler are disabled during the baseline measurement.

KWOK simulates 30,001 nodes and 10,000 pods. It does not start those containers
or exercise their data plane. Яnetes also has real nodes and background pods;
their counts are recorded in `preflight.json`. Node LISTs select `type=kwok`;
pod LISTs select the dedicated benchmark namespace. Storage databases are
existing instances, not freshly formatted disks.

## Protocol

`hack/bench/run.sh KUBECONFIG CONTEXT UNIQUE_TAG` runs in the builder. Defaults
are `NODES=30001 PODS=10000 SETTLE=180`. It refuses an existing output directory,
nonempty synthetic node population, old KWOK leases or a nonempty benchmark
namespace. The new namespace is `bench-UNIQUE_TAG`. Creation errors, including
AlreadyExists, fail the run. Readiness and count mismatches also fail it.

Node creation uses 200 workers. KWOK then starts with lease parallelism 256;
its private minified kubeconfig exists only for that process and is removed on
exit. The timer for all nodes Ready starts immediately before KWOK. After
readiness the runner waits 180 seconds, samples lease age, and reads the node
table twice. Lease ages are measured at LIST completion, including the time
needed to retrieve that list.

JSON and protobuf are explicit, separate modes. Each has one measured first
LIST pair, then three batches of eight pairs with four workers. A pair lists
the selected nodes and the still-empty pod namespace. The first measured
request is not a claim of a cold cache: KWOK and earlier observations already
use the API. Compression is disabled. Every report records actual response
Content-Type, total response bytes, errors and latency percentiles; the runner
rejects an unexpected content type. The comparison reports the median batch
time and retains each repeat. LIST times include the network exchange and
typed client-go decoding, not just server-side execution. The load generator
runs in the builder's Go container (8-CPU, 16-GiB limits); its resource use is
not included in the control-plane or storage counters below.

Finally, 200 workers create the pods. Their selector restricts placement to
KWOK nodes. The Running timer starts before creation, so it includes admission,
scheduling and simulated status updates. Completion observations poll after a
five-second pause between requests; the observation itself has a cost.

The runner stops its own KWOK process on completion and leaves API objects for
inspection. Use a new tag for another run. Do not delete unrelated workloads
to satisfy the empty-population preflight.

## Resource collection

`hack/bench/workshop-run.py` invokes the runner through the workshop connection
and collects cgroup v2 counters once per second. Pass explicit workshop
`--kubeconfig`, `--context`, `--namespace`, `--side`, `--tag` and `--output`.
This helper uses the existing stand's legacy VM paths from the handoff.

`collect.sh` reads each of the three systemd cgroups inside the selected VM.
`collect-storage.py` reads the storage container through one persistent exec
stream, using shell builtins even in the minimal etcd image. The local client
timestamps storage samples and records each round-trip duration.

`summarize.py` restricts counters to the run's recorded start and end. Total CPU time is the cumulative CPU-time delta; mean CPU divides that
delta by elapsed wall time. The settled
window is the last 30 seconds of the 180-second pause. Memory is
`memory.current`, including file cache; the maximum is the largest one-second
sample, not RSS or the kernel's lifetime peak. Combined control-plane memory
is summed at each common timestamp before taking its maximum.

The helper records service PIDs, start times, restart counts and binary hashes
before and after each run, and fails if they change. It also verifies the storage pod UID, container ID, image ID and restart
count before and after the run. It never exports the temporary KWOK kubeconfig. The summary rejects failed runs, mismatched counts,
unexpected encodings and incomplete resource sampling.

After retaining a successful report, `cleanup.py --kubeconfig CONF --context
CONTEXT --run /work/bench/TAG` removes only that run's synthetic objects. It
checks the empty preflight, exact object names, creation times and lease owner
UIDs before deleting anything; every DELETE carries a UID precondition. It
retains namespaces and saves the inspected inventory and cleanup receipt.

## Interpretation

Upstream stores and returns managedFields; Яnetes does not implement field
ownership. Their response sizes and work per object therefore differ. Nanny
also implements fewer controllers than kube-controller-manager. Both Ya
controllers use their default client limit of 500 QPS; upstream uses its own
defaults. These are distribution configurations, not otherwise identical
servers with one substituted storage library.

One fresh pair and three repeated LIST batches describe this stand. They do
not establish high availability, recovery behavior, performance at 100,000
nodes, or the cost of 30,001 real kubelets. Functional checks of opt-in services
and upstream conformance are separate experiments.

## Results — 2026-11-01

Successful pair: `up-final1` and `ya-final1`, runtime source `9d633a5`.
All creation and LIST requests succeeded; all 30,001 nodes became Ready and
all 10,000 pods became Running. Control-plane processes and storage container
identities remained unchanged during each run. Both control planes were
restarted before their respective measurement; storage instances were retained.
The first run's synthetic objects were cleaned before the second run.

The upstream preflight had no nodes or pods. Яnetes had three real nodes and
14 background pods. Its namespace policies and two optional services were
disabled for the baseline. The two recordings cover approximately 695 and
445 seconds respectively; the exact boundaries are in the JSON timeline.

| Measurement | Unit | Upstream | Яnetes |
|---|---|---:|---:|
| Create nodes | s | 11.080 | 7.692 |
| All nodes Ready after KWOK starts | s | 81.532 | 79.660 |
| Lease age p99 at list completion | s | 15.099 | 22.165 |
| kubectl node table, median of 2 | s | 12.391 | 11.140 |
| json first LIST pair | s | 5.560 | 3.116 |
| json 8 LIST pairs, median of 3 | s | 23.152 | 7.011 |
| json response bytes per LIST pair | MiB | 94.613 | 56.784 |
| protobuf first LIST pair | s | 1.403 | 3.327 |
| protobuf 8 LIST pairs, median of 3 | s | 10.980 | 3.612 |
| protobuf response bytes per LIST pair | MiB | 61.987 | 27.278 |
| Create pods | s | 14.807 | 27.904 |
| All pods Running from creation start | s | 266.351 | 100.282 |
| control-plane CPU time, whole run | CPU-s | 2680.767 | 1657.328 |
| control-plane mean CPU, whole run | cores | 3.858 | 3.728 |
| control-plane maximum sampled memory | MiB | 6870.078 | 2999.676 |
| control-plane settled mean CPU | cores | 3.877 | 3.700 |
| control-plane settled median memory | MiB | 5040.117 | 1849.510 |
| storage CPU time, whole run | CPU-s | 598.676 | 860.538 |
| storage mean CPU, whole run | cores | 0.862 | 1.939 |
| storage maximum sampled memory | MiB | 1636.902 | 13686.184 |
| storage settled mean CPU | cores | 0.985 | 2.112 |
| storage settled median memory | MiB | 1140.344 | 12045.492 |

[Structured report, repeats, response sizes and resource windows](benchmark-2026-11-01.json)
· [CSV](benchmark-2026-11-01.csv). Raw per-run reports and one-second samples
are retained under `/work/bench/{up-final1,ya-final1}` and in the delivered
`yanetes-evidence.zip`. The archive also contains UID-guarded cleanup receipts.

The result is mixed: node creation and repeated LIST batches are faster here;
pod creation, the first protobuf LIST and lease-age p99 are worse. The full
pod-to-Running path is faster with this scheduler/controller configuration.
The API/controller processes use less memory, while the YDB container uses
substantially more than etcd. Different response sizes, feature coverage and
controller QPS limits prevent attributing these differences to a single
language or storage engine. No independent repeat of the full pair was made.
