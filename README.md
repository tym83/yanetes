# Яnetes

[Русская версия](README.ru.md)

Яnetes implements the Kubernetes control plane on
[userver](https://github.com/userver-framework/userver) and
[YDB](https://github.com/ydb-platform/ydb). Its API server, controllers and
scheduler are written from scratch. Upstream kubelet, kube-proxy, containerd,
flannel and CoreDNS run the workloads; ordinary kubectl and Helm use the
Kubernetes API.

| Part | What it is | Where |
|---|---|---|
| **yapi** | API server: C++20, userver, YDB as the only storage | `yapi/` |
| **nanny** | Controllers (deployments, statefulsets, jobs, GC, quotas, …), Go | `pkg/nanny/`, `cmd/nanny/` |
| **yplanner** | Scheduler with affinity, host ports and preemption, Go | `pkg/yplanner/`, `cmd/yplanner/` |
| **superapp** | Optional namespace policies, admission and service API | `pkg/superapp/`, `cmd/superapp/` |
| **ya** | Client for the distribution's services | `cmd/ya/` |
| Node side | Upstream kubelet, kube-proxy, containerd, flannel, CoreDNS | `hack/workshop/`, `deploy/addons/` |

## Install

[INSTALL.md](INSTALL.md) installs Яnetes from the catalog of Cozystack, with Helm
in any Kubernetes, and in kind. You get a control plane in one pod with a
kubeconfig; workers are virtual machines and are optional. Without them no pod
runs. The same page installs the handbook and five
[browser labs](marketplace/labs).

## Namespace services

`ya enable` connects a namespace to the optional services. Pods pass five
hiring stages, including an HTTP exercise run by Yandex Tank, before joining
a team. Search uses a locally trained CatBoost model and reports ranking
restrictions through Webmaster. Demand changes a real ResourceQuota; Lavka
preloads images; Tracker requires an approved ticket for changes. Plus adds
priority and persistent points that can be redeemed for CPU budget.

The same client handles Helm with Elements, captcha, Alice, Product API
conversion, namespace reorganization, museum mode and release names. The
separate `yanetes-1922` scheduler profile uses the ranking model for placement.
Commands and limits are described in [SERVICES.md](docs/SERVICES.md).
Ordinary namespaces use the standard path.

## Validation and scale

The final runtime (`9d633a5`) passed **462/462** upstream Kubernetes v1.37.1
conformance tests with RBAC enabled on three real nodes: **r19 433/433 + s12
29/29**, 2026-11-01. Binary hashes and service processes remained unchanged
through both suites. C++ tests passed **18/18**; Go package tests and the race
checks passed. Optional services also passed independent and combined live
acceptance scenarios, including rejection paths and Plus restart recovery.

A fresh paired run used **30,001 KWOK nodes and 10,000 simulated pods**.
Each control-plane VM had 4 vCPU and 8 GiB; each external storage container
had limits of 8 CPU and 16 GiB. The VMs run on different workshop hosts.

| Scenario | Upstream | Яnetes |
|---|---:|---:|
| Create nodes | 11.08 s | 7.69 s |
| All nodes Ready after KWOK starts | 81.53 s | 79.66 s |
| Create pods | 14.81 s | 27.90 s |
| All pods Running from creation start | 266.35 s | 100.28 s |
| json 8 LIST pairs, median of 3 | 23.15 s | 7.01 s |
| protobuf 8 LIST pairs, median of 3 | 10.98 s | 3.61 s |

LIST batches contain eight node/empty-pod LIST pairs with four workers;
the table gives the median of three batches. Response sizes differ because
Яnetes has no managedFields. The complete result includes the slower first
protobuf request, lease ages, CPU, memory and the background workload:
[BENCHMARK.md](docs/BENCHMARK.md). This compares the two distribution
configurations, including their different controller defaults.

Conformance does not imply every upstream feature is implemented. Apply merges
objects without field ownership or `managedFields`. Client authentication uses
bearer tokens; x509 client authentication and CSR bootstrap are absent. Nanny
does not include HPA, PV binding or certificate-signing controllers. Built-in
defaulting and validation are partly handwritten. The current stand has one
control-plane instance and one local-YDB instance; failover has not been tested.

## Building and running

Builds and heavy checks run in the workshop cluster: a builder pod, storage
pods and virtual machines. Prepare that environment using
[HANDOFF.md](docs/HANDOFF.md), which also documents the existing stand's legacy
paths. The scripts are not a general-purpose laptop installer;
[INSTALL.md](INSTALL.md) is.

```sh
NS=tenant-yandexnetes hack/dev/build.sh
# In the prepared builder, after deploying the build:
COMMIT=SOURCE_COMMIT bash /work/src/hack/dev/conformance.sh r20 s13
python3 /work/src/hack/dev/conformance-report.py \
  --parallel r20 --serial s13 --commit SOURCE_COMMIT --output /work/e2e/report-r20
```

See [ROADMAP.md](docs/ROADMAP.md) for completed scope and remaining work.

## Not affiliated

Яnetes is an independent satirical project. It is not affiliated with,
endorsed by or sponsored by Yandex LLC or any of its affiliates. It uses
userver and YDB as any user of those open source projects would. Names of
other companies and products belong to their owners.

## License

[Apache License 2.0](LICENSE).
