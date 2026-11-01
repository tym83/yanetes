# Яnetes — handoff

[Русская версия](HANDOFF.ru.md)

Everything someone picking this project up needs: what it is, how it is
built and run, where it stands, what is next, and the rules of the house.
Written 2026-11-01. The repository is the source of truth; when this file
and the code disagree, the code wins and this file is stale.

## 1. What this is

**Яnetes** (ASCII `yanetes`, Go module `github.com/tym83/yanetes`) is "Kubernetes without Kubernetes": a
Kubernetes whose thinking parts are written from scratch on Yandex's open
source stack, while the node side is upstream.

| Layer | What | Where |
|---|---|---|
| API server | **yapi**, C++20 on [userver](https://github.com/userver-framework/userver) 3.3-rc | `yapi/` |
| Storage | **YDB** directly (no etcd): tables `objects`, `revisions`, `events`, `compactions` | `yapi/src/store.*` |
| Controllers | **nanny**, Go, client-go | `pkg/nanny/`, `cmd/nanny/` |
| Scheduler | **yplanner**, Go | `pkg/yplanner/`, `cmd/yplanner/` |
| Node side | upstream kubelet, kube-proxy, containerd, flannel, CoreDNS | `hack/workshop/node-cloud-init.yaml`, `deploy/addons/` |

It is satire with a straight face: the joke (a company that rewrites
everything itself) is carried out for real, measured with upstream's own
tests. The research behind it is in `research/` (stack facts, lore); the
original design draft is `docs/design.ru.md` (Russian, historical). Implemented
namespace services and their limits are described in [SERVICES.md](SERVICES.md).

A running journal of the work, in Russian, is kept in `SESSION_LOG.md` at
the repository root (git-ignored, local to the owner's machine).

Status in one line: **passes upstream conformance 462/462 in one run**
(Kubernetes v1.37.1, RBAC on) and runs **30 001 KWOK nodes** on a 4-vCPU
control plane. The paired comparison and its scope are documented in §6.

## 2. Architecture

### yapi (C++)

One userver service. Components (`yapi/src/main.cpp` registers them):

- `yapi-store` (`store.*`): YDB access. Writes go through a per-resource
  **batcher** (group commit: many writes per transaction, `kMaxBatch`
  256). Each resource has its own revision counter (`revisions` table) —
  unlike etcd's global one; several fixes exist because of that (see
  `Compact` bumping idle resources, §7). The event log (`events`) is
  compacted in rounds with a 150 s delay between them. Each round expires
  revisions before deleting up to 1000 event keys per transaction, with a
  30 s cleanup budget. Lists read YDB 1000 rows at a time in
  one snapshot transaction.
- `yapi-watch` (`watch.*`): the **watch cache**. Per resource: every
  object in memory plus a window of the last 100 000 events, each carrying
  the previous version of the object (`WatchEvent::prev`). Serves watches,
  lists (once caught up with the store) and admission reads
  (`Store::ListInformed/GetInformed`).
- `yapi-auth` (`auth.*`): static tokens file, ServiceAccount JWTs (RS256,
  TokenRequest/TokenReview), OIDC discovery.
- `yapi-rbac` (`rbac.*`): RBAC authorizer with aggregation; reconciles
  upstream's default policy at start from `yapi/bootstrap/rbac/*.yaml`
  (dumps of upstream's `bootstrappolicy/testdata`, plus `components.yaml`
  for flannel and CoreDNS). `system:masters` bypasses; group
  `system:nodes` gets ClusterRole `system:node`. Impersonation is in
  `api.cpp` (`Api::Impersonated`).
- `yapi-services` (`services.*`): ClusterIP allocation through
  `IPAddress` objects (as upstream since 1.33), NodePorts.
- `yapi-crds` (`crds.*`, `schema.*`, `openapi.*`): CustomResourceDefinitions —
  structural schemas, pruning, defaulting, versions and conversion, scale
  and status subresources, printer columns, published OpenAPI v2/v3.
- `yapi-webhooks` (`webhooks.*`): admission and conversion webhooks.
  Calls go to a ready endpoint of the service (`routing.*`), not its
  ClusterIP.
- `yapi-policies` (`policies.*`, `cel.*`): ValidatingAdmissionPolicy and
  MutatingAdmissionPolicy on an own CEL implementation (parser, type
  checker with cel-go's error wording, evaluator; tests `cel_test.cpp`).
- `yapi-aggregator` (`aggregator.*`): APIService proxying with a
  front-proxy client certificate, discovery of remote groups, availability
  conditions; publishes `kube-system/extension-apiserver-authentication`.
- `yapi-protobuf` (`proto.*`): decodes protobuf request bodies into JSON
  and encodes answers back (objects, lists, Status, watch frames) when the
  client asks for `application/vnd.kubernetes.protobuf` first, using
  upstream `generated.proto` files and hints (`hack/protohints`). Encoded
  objects are cached per uid, resourceVersion and type; lists are put
  together from item bytes. `hack/protocheck KUBECONFIG` compares what a
  JSON client and a protobuf client decode for ~30 types.
- The HTTP handler `Api` (`api.*`, ~2.5k lines): routing, discovery
  (incl. aggregated v2), CRUD, patch (merge, JSON, strategic, server-side
  apply), watch, field validation, tables, proxy/exec/attach/port-forward/
  logs to kubelets (`kubelet.*`), subresources, admission chain
  (`admission.*`, `validation.*`, `objects.*`), conversions between
  served shapes (`conversion.*`).

### nanny (Go)

Implemented controllers include namespace (ordered
deletion), ServiceAccount and root CA, garbage collector (metadata
informers, foreground/orphan, cycle breaking), ReplicaSet,
ReplicationController, Deployment (incl. proportional scaling),
StatefulSet, DaemonSet, ControllerRevision history, Job (incl. indexed,
success policy, per-index backoff, pod failure policy), CronJob,
EndpointSlice and Endpoints and mirroring, node IPAM, node lifecycle
(taints, NoExecute eviction), pod GC, ResourceQuota, disruption (PDB),
TTL-after-finished. One file per controller in `pkg/nanny/`.
HPA, persistent-volume binding and certificate signing are not implemented.

### yplanner (Go)

Filters (taints, node affinity/selector, resources, host ports, pod
affinity/anti-affinity), least-allocated scoring, preemption
(`preempt.go`), an informer-fed cache of what each node holds
(`cache.go`), node sampling like upstream's `percentageOfNodesToScore`,
asynchronous binding.

The optional `yanetes-1922` scheduler profile uses the exported CatBoost model
after filtering. It is a separate systemd service; the default profile keeps
least-allocated scoring. The model has 1922 inputs, with 50 used by its trees;
training uses the project's synthetic data, not an industrial search model.

### Namespace services and ya

`pkg/superapp` and `cmd/ya` implement hiring with real Yandex Tank reports,
ranked search and proxying, demand quotas, Lavka, Tracker/owner approvals,
captcha, Product conversion, declaration migration, a read-only museum,
Helm/Elements, Alice, source counts and release cities. Plus adds priority,
persistent cashback and redemption into CPU budget. Only the eight-screen
cancellation flow was excluded; Plus switches off immediately.

Namespaces opt in through `superapp.yanetes.io/enabled=true`; policy is an
ordinary ConfigMap. HTTPS 7443 checks TokenReview and SubjectAccessReview.
The controller runs as its own ServiceAccount, renewing its token hourly.
`hack/superapp/deploy.sh` installs it beside the core without restarting yapi.
See [SERVICES.md](SERVICES.md) for commands, permissions and known limits.

### Compatibility boundaries

Apply merges objects without field ownership; managedFields are absent.
Authentication uses bearer tokens, including ServiceAccount JWTs. OIDC discovery
is for those tokens, not external OIDC user authentication. Client x509 and CSR
bootstrap are not implemented. Built-in defaulting and validation are partly
handwritten. The OpenAPI v2 protobuf response remains incompatible with some
generic kubectl validation paths; the installer sends concrete objects through
the supported API, and the live Helm 3.19 scenarios pass. Passing conformance
does not establish support for every upstream feature or CNCF certification.

## 3. The stand

Everything heavy runs in a tenant of the "workshop" Cozystack cluster
(Hetzner bare metal, 3 × 96-core AMD EPYC Genoa, 128 GiB). Nothing heavy
on a laptop.

- Admin kubeconfig: `~/workshop.txt`, context `admin@workshop`, namespace
  `tenant-yanetes`. `hack/dev/k.sh` wraps that kubectl.
- Tenant manifest `hack/workshop/tenant.yaml` (quota 100 CPU / 128 GiB).
- Pod **builder** (`hack/workshop/builder.yaml`): container `cxx`
  (userver image, builds yapi) and `go` (builds Go, runs e2e and KWOK).
  Disk `/work`: `src` (synced sources), `build/yapi` (CMake/Ninja
  Release, ccache), `bin` (kubectl, kwok, nanny, yplanner, perf), `e2e`
  (tests), `proto`, `openapi`, `run` (PKI, tokens, kubeconfig of the stand:
  `/work/run/admin.conf`), `perf` (KWOK config), `bench` (comparison).
  `hack/dev/prepare-builder.sh` documents how `proto`, `openapi` and `e2e`
  were made.
- Pod **ydb** (`hack/workshop/ydb.yaml`): local-ydb, 8 CPU / 16 GiB,
  100 GiB replicated (DRBD) volume. Log level lowered to 3 in
  `/ydb_data/cluster/kikimr_configs/config.yaml` (§7).
- VMs (KubeVirt via Cozystack `VMInstance`, Ubuntu 24.04, 4 vCPU / 8 GiB):
  - **yx-1**: control plane (yapi, nanny, yplanner as systemd units from
    `/opt/yanetes/current`), also a node with taint
    `node-role.kubernetes.io/control-plane:NoSchedule`.
  - **yx-2**, **yx-3**: workers (`hack/workshop/node.sh NAME`).
  - **yx-bench**: upstream kube-apiserver/controller-manager/scheduler for
    comparisons (`hack/bench/upstream.sh`), with pod **etcd**
    (`hack/bench/etcd.yaml`, same limits and volume as ydb).
- SSH into a VM: `virtctl --context admin@workshop -n tenant-yanetes ssh ubuntu@vmi/vm-instance-yx-1` (with `KUBECONFIG=~/workshop.txt`).
- The stand running on 2026-11-01 predates the rename: its namespace is
  `tenant-yandexnetes` and its VMs keep `/opt/yandexnetes` and
  `/etc/yandexnetes`. Pass `NS=tenant-yandexnetes` to the scripts to reach
  it. This selects the namespace only: existing systemd units still use
  the old paths. Until those units and node configurations are migrated,
  deploy with the pre-rename script in restart mode:

  ```sh
  git show 4517a8d:hack/workshop/control-plane.sh > /tmp/yanetes-legacy-deploy.sh
  NS=tenant-yandexnetes bash /tmp/yanetes-legacy-deploy.sh yx-1 restart
  ```

  The current scripts lay out `/opt/yanetes` and `/etc/yanetes`; their
  restart mode does not migrate existing units. A full migration needs
  the control-plane and worker configurations to be moved together.

## 4. Build, deploy, test

```sh
hack/dev/build.sh                          # sync + build yapi (+unit tests), nanny, yplanner, perf
hack/workshop/control-plane.sh yx-1 restart  # atomic release on yx-1, restart services
hack/workshop/control-plane.sh yx-1          # full install: certs, config, units (needed after config changes)
```

The deploy bundles binaries, the libraries ldd names, `/work/proto`,
`/work/openapi` and the RBAC bootstrap into a release directory that the
VM fetches from the builder over the pod network (`:8099`) and switches
to with a symlink — copying libraries over a running process caused
SIGBUS once.

Unit tests: `yapi_unittest` (gtest: CEL, patch, selectors, objects),
`go test ./...` (deployment proportions, scheduler cache, protobuf hints).
The build helper runs both test suites and stops on build or test failure.

The build helper also regenerates protobuf hints from all four upstream
staging directories; `hack/dev/prepare-builder.sh` prepares those inputs
on a new builder. `go run
./hack/protocheck /work/run/admin.conf` (from `/work/src`) checks live
lists and watches plus explicit ephemeral-container and identity-extra
fixtures in both JSON/protobuf directions. Fixtures are removed afterward.

Conformance runs in the builder's Go container. Use fresh run tags and the
commit of the deployed runtime; the helper preserves both suite exit codes:

```sh
COMMIT=SOURCE_COMMIT bash /work/src/hack/dev/conformance.sh r20 s13
python3 /work/src/hack/dev/conformance-report.py \
  --parallel r20 --serial s13 --commit SOURCE_COMMIT --output /work/e2e/report-r20
```

The parallel suite contains 433 tests, the serial suite 29. The report helper
checks that all 462 executed conformance cases are distinct and passed, with
matching binary hashes. Its exported XML omits test streams, which may contain
temporary credentials. Keep raw JUnit private. Record deployed service PIDs,
start times and hashes before and after the full run as well.

Never restart yapi while a run is going. Clean leftovers of killed runs
before a new run (namespaces, CRDs, webhook configurations, APIServices,
IngressClasses, fake nodes): stale admission webhooks broke unrelated
tests more than once.

## 5. Conformance history and state

- First clean full run: r15 + s8 on 2026-10-31, **462/462**, commit
  `ac63964`, 3 nodes, RBAC on.
- r16 + s9 on 2026-11-01: **427/433 + 29/29**. The six failures were two
  ephemeral-container tests, ServiceAccount credential extras, OIDC
  discovery, the sample API server and expired list continuation.
- Repairs: `2bb484c` preserves embedded protobuf fields without `name=`
  tags and `ExtraValue` slices; `963cb03` separates logical compaction
  from deleting events in batches of 1000; `73d175d` limits physical
  cleanup to 30 s per round. An isolated YDB check verified batches
  1000/1000/500/0 and preservation of an event newer than the cutoff.
  The stale `default/kubernetes` endpoint was restored from builder:6444
  to yx-1:6443. **f91: 6/6**, `protocheck`: **0 problems** (four reproduced
  before the fixes), C++ unit tests: **17/17**, `go test ./...`: green.
- Post-optimization clean full run on `73d175d`, 2026-11-01: **r17 433/433 + s10 29/29
  = 462/462**, with RBAC on, three nodes. Durations: 13m35s and 16m28s.
  Both exit codes are zero; JUnit confirms 462 distinct conformance tests.
  The binary hashes match between suites and the deployed yapi, whose PID
  and start time stayed unchanged throughout. All nodes are Ready after
  the run, with no test namespaces or cluster-scoped test leftovers.
  Supervisor:
  `/work/e2e/full7.sh`, output `/work/e2e/full7.out`. Each run records
  the commit and binary hashes in `build.txt` and its result in `exit-code`.
  This includes the performance changes and encoded-object cache that
  were absent from the first clean run.
- Final runtime `9d633a5`, 2026-11-01: **r19 433/433 + s12 29/29 =
  462/462**, after all namespace services and Plus were implemented. Suite
  durations: 940.552 s and 973.303 s. Both exits are zero; the exported JUnit
  metadata confirms 462 distinct executed tests. PIDs, start times and hashes
  of yapi, nanny, yplanner, superapp and the ranking service were unchanged
  across the entire run. Reports: `/work/e2e/{r19,s12}`; sanitized export:
  `/work/e2e/report-final1`. The preceding r18 + s11 run on `0fb793a` also
  passed 462/462. C++ tests: **18/18**; Go package tests and targeted race
  checks passed. Live scenarios: `live3`, `controls2`, `reorg1`, `extras3`,
  `plus1`, `combined2`; Plus account state also survived a real service restart.
  Serial tests removed several standalone demonstration pods. The sponsored
  pod was recreated, and a fresh `plus2` scenario passed before final captures;
  no runtime code was changed after conformance. Replacement chart pods
  also needed a new Platform assignment (the command targets a Pod, not its
  controller template). Final health: three Ready real nodes, 17 Ready pods,
  zero KWOK nodes/leases and zero conformance namespaces. Two additional
  `ya-video-*` namespaces retain the live recording examples.
- Tests known to be flaky under load, not reproduced alone: Node lifecycle
  (`should run through the lifecycle of a node`, hangs at Update under
  heavy parallel load and leaves its fake node, which then fails other
  tests' "all nodes ready" check), DaemonSet rollback (rare).
- Not conformance, failing by design: VAP `can restrict access by-node`
  (needs upstream's graph node authorizer), gRPC probe TLS mode (alpha
  gate).

## 6. Performance

The protocol and stand are described in [BENCHMARK.md](BENCHMARK.md).
`hack/bench/run.sh KUBECONFIG CONTEXT UNIQUE_TAG` writes a directory
`/work/bench/UNIQUE_TAG`, with separate JSON and protobuf results, observed
encodings, byte counts, exact completion checks and an exit code.
`workshop-run.py` adds CPU/memory samples and process provenance;
`summarize.py` verifies the pair and produces JSON, CSV and Markdown.

The earlier table mixed observations from different builds, including a
7.7-second pod-creation claim without a corresponding paired raw report.
It has been removed. The final pair is `up-final1` / `ya-final1` on
2026-11-01, runtime `9d633a5`: every request succeeded, 30,001 nodes became
Ready and 10,000 pods became Running on both sides. Pod creation took
14.807 s upstream / 27.904 s Яnetes; the complete path to Running took
266.351 s / 100.282 s. The full table includes the slower first protobuf
request and lease-age p99, response sizes and both CPU/memory layers.
See [the structured report](benchmark-2026-11-01.json). Synthetic objects
from these two runs were removed with name/time/owner checks and UID
preconditions; original namespaces and applications were retained. All
five services and the six demonstration namespace policies were restored.

## 7. Lessons that cost time

- YDB returns at most 1000 rows per query and the client default timeout
  is 1 s: anything listing more must page (see `Store::List`).
- local-ydb at log level NOTICE wrote a 24 GB log onto its data volume;
  together with DRBD I/O the PDisk stalled ("blob storage not discovered").
  The env var `YDB_DEFAULT_LOG_LEVEL` is ignored on an existing cluster.
- Per-resource revisions: a resource nobody writes stays at the compacted
  revision; compaction now moves it on by one (etcd's global revision
  always moves).
- A range DELETE of accumulated events exceeded YDB's 64 MiB transaction
  buffer and stopped compaction of all later resources. Expire resources
  first, then use bounded key batches with
  [DELETE ... ON](https://ydb.tech/docs/en/yql/reference/syntax/delete)
  and a 30 s cleanup budget. About 44 million events had accumulated before
  this repair.
- Update must not create objects except for kinds whose upstream strategy
  allows it (leases, endpoints, events, limitranges, services,
  runtimeclasses, RBAC) — a controller updating a stale copy has to hear
  NotFound.
- Protobuf decoding needs hints protobuf does not carry: pointer and
  non-omitempty scalars (zero values), inlined structs, renamed fields
  (`hack/protohints`). Regenerate with staging paths, not `go list`.
  Tags can omit `name=` (`EphemeralContainerCommon`); `ExtraValue` is a
  JSON string slice but a protobuf message with an `items` field.
- Starting another yapi against the same YDB rewrites the bootstrap
  `kubernetes` service and endpoints. Use a separate database for an
  alternate server; run `protocheck` against the existing server. An old
  builder:6444 endpoint caused the OIDC and sample API server failures.
- Webhooks: dial endpoints, not ClusterIPs (kube-proxy lags on new
  services). userver's async DNS ignores `connect_to`; use getaddrinfo.
- KWOK's default lease parallelism (4) cannot keep 30 000 leases fresh;
  set 256 (real kubelets renew in parallel anyway).
- `kubectl auth can-i --as` needs impersonation support or it silently
  answers for the caller.

## 8. Completed delivery and further work

All accepted namespace services are implemented, including Plus benefits.
Only the eight-screen cancellation flow was excluded; `ya plus off` is
immediate. See [SERVICES.md](SERVICES.md), [ROADMAP.md](ROADMAP.md) and the
validation records above. The final article, live captures, raw measurement
reports and evidence archive are saved directly in the owner's `~/Downloads`.

Further engineering work is separate from this delivery:

1. Field ownership and `managedFields`, client x509/CSR bootstrap, missing
   controllers and broader generated validation.
2. Failure/recovery experiments and multi-instance control-plane/storage setups.
3. Scale to 100,000+ KWOK nodes with more CPU; inspect both object caches and
   node-controller cost rather than extrapolating this 4-vCPU result.
4. CI, a separate etcd_proxy comparison, and Porto through portoshim (whose
   Kubernetes-library version needs investigation).
5. Review the final README with the owner before publication or changing
   repository visibility. Source is on `feat/skeleton`; deployment still uses
   the legacy paths in §3. Article preparation does not publish it.

## 9. Rules of the house

- Name: **Яnetes** (Cyrillic Я + "netes"), ASCII `yanetes` wherever
  only ASCII goes (module path, paths, namespaces). No Yandex logos or branding; the README says
  it is not affiliated with Yandex LLC and is satire. Reason: trademark
  risk.
- Languages: code, comments, commits, PRs, documentation in **English**
  (documentation also gets a `.ru.md` copy); the article in **Russian**.
- Git: target public repository github.com/tym83/yanetes; work on feature
  branches, never on main. Every commit `--signoff` and exactly one trailer
  `Assisted-by: LLM`; no other AI attribution anywhere (no
  Co-Authored-By, no "generated with" in code, docs or PRs). Semantic
  commit messages that say why, not what. The repo will be the owner's
  personal one (`tym83/*`): PRs ready (not draft), merge after green CI.
- Code style: match the surrounding code — comments explain why, in full
  sentences; no comment noise.
- Heavy work only in the workshop cluster. Always pass explicit
  `--kubeconfig`/`--context` to kubectl.
- Do not delete data you did not create; leftovers of test runs on the
  stand are fair game.
