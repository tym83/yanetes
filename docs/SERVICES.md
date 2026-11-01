# Namespace services and the ya client

[Русская версия](SERVICES.ru.md)

The optional `superapp` service adds admission, controllers and an authenticated
HTTP console to Яnetes. `ya` operates those services and delegates ordinary
commands to kubectl. The API server, default scheduler and ordinary namespaces
retain their normal behavior. A namespace opts in with
`superapp.yanetes.io/enabled=true`; its policy is a ConfigMap named
`yanetes-policy`. The service runs as its own ServiceAccount.

## Installation on the workshop stand

Run `NS=tenant-yandexnetes hack/dev/build.sh` to build and test all binaries in
the builder. The running stand still uses the legacy paths described in
[HANDOFF.md](HANDOFF.md); do not replace its primary control-plane units with
the renamed paths without migrating their configuration.

On the interview host, install Python 3.12, `python3-venv` and Git. Copy
`hack/superapp/prepare-tank.sh`, `tank-requirements.txt` and `tank_compat.py` into
one directory and run `bash prepare-tank.sh` as the service user. It installs
the pinned Yandex Tank revision into `/home/ubuntu/yanetes-tank-venv`, adapts
one pandas 2 call and fixes two BFG reader races. The compatibility helper
checks that all 250 supplied records survive both a final drain and a
concurrent producer. This is actual Yandex Tank, with these documented patches.

`NS=tenant-yandexnetes hack/superapp/deploy.sh yx-1` installs the API resources,
a serving certificate signed by the stand CA, and two separate systemd units:

- `yanetes-superapp`: HTTPS on port 7443, admission and namespace controllers.
- `yanetes-ranking`: the optional `yanetes-1922` scheduler profile.

The installer does not restart yapi. The external controller renews its own
ServiceAccount token hourly. Its kubeconfig and private key travel through
SSH, outside the binary download directory. The installer expects the
builder, PKI and control plane to exist already.

All examples below assume an alias with explicit cluster and namespace:

```sh
alias ya='ya --kubeconfig /work/run/admin.conf --context ya --superapp https://10.244.0.155:7443 -n shop'
ya enable --stage-seconds=1
ya approve DEPLOY-1922
ya helm --ticket=DEPLOY-1922 install shop /work/src/hack/superapp/chart
ya status
ya get pods
```

`enable` defaults to hiring, search, taxi, Lavka, Tracker and captcha.
`--features=search,lavka` selects a smaller set. The invoking Kubernetes user
becomes the owner unless `--owner` is given. `ya policy` changes budgets and
clock/rate settings. Policy updates and ticket approvals require the owner
or a cluster administrator. Normal namespace writers cannot approve their own
changes. `ya disable` removes the opt-in label, releases interview readiness
gates and removes only the demand quota owned by this service.

## Behavior

**Hiring.** New Pods receive five readiness gates. A real Tank exercise makes
nine HTTP requests at 3 requests/s to the first declared container port. All
recorded requests must succeed within one second, and the report must contain
at least nine responses. A process exit code alone is insufficient. The Pod
advances through Algorithms, AdvancedCode, Architecture and TeamMatching;
`ya team POD TEAM` completes hiring. It assigns the concrete Pod; a replacement
needs another assignment unless its template already specifies a team.
A failed exercise waits six months before
the next attempt. A month is 30 days by default; `--month-seconds=10` makes
that wait one minute in demonstrations. Section clocks default to ten seconds.
The first port must serve HTTP. Non-HTTP workloads need a suitable probe or
must use a namespace without hiring.

The controller owns interview and delivery annotations; admission rejects
forged results. `ya node interview NODE TEAM` gives an explicitly enrolled
node a scheduling taint and runs a probe Pod on that node. The taint lifts
after the probe passes hiring. `ya node withdraw NODE` removes the enrollment,
its own taint and its owned probe; unrelated taints are preserved.

**Search.** `ya get pods` presents advertisements, a cluster answer and ranked
organic results. `ya webmaster` explains Minusinsk (paid ownership links),
Baden-Baden (more than 64 labels) and AGS (no observed traffic for 15 minutes).
`ya proxy SERVICE/PATH` selects a ready endpoint using the same model and
records actual HTTP requests and latency. These observations are process-local;
they reset with the service. Ordinary Kubernetes Service routing is unchanged.
Paid-link Service declarations are rejected when search is enabled.

The CatBoost/YetiRank model is trained on synthetic policy data by
`hack/ranking/train.py`: 48 trees, depth 4, fixed seed, 1,922 inputs. Eight inputs
describe readiness, free resources, traffic, label pressure, restarts, query
match and deletion. The other 1,914 are hashed identity/label bins. The current
trees use 50 of the inputs. This is our own small model, not a production
Yandex model or dataset. Go inference is checked against predictions generated
by CatBoost. Pods with `spec.schedulerName: yanetes-1922` also use it for node
scoring after the normal scheduling filters; the default scheduler profile
keeps its least-allocated scoring.

**Taxi and Lavka.** Demand is `1 + 1.7 × pending/total`, capped at 2.7; congestion
is that ratio on a 0–10 scale. This describes the scheduling queue, not measured
network congestion. The original CPU budget divided by demand becomes the
enforced `yanetes-demand` ResourceQuota. Reconciliation never divides an
already reduced budget again. `ya node comfort-plus NODE` enrolls a node;
Pods annotated `superapp.yanetes.io/class: comfort-plus` get that node selector
and priority 2000 (economy: 1000). Resource requests are required by CPU quotas.
Lavka compares the last application container's start timestamp with creation
time and reports delivery or a missed deadline (15 minutes by default).
`ya lavka IMAGE...` installs a DaemonSet in `yanetes-system` that uses read-only
OCI image volumes to warm the eligible workers' caches without running the
downloaded images.

**Plus.** `ya plus on` opts an enabled namespace into the subscription;
`ya plus off` disables it immediately. New pods receive PriorityClass `ya-plus`
with priority 3000; existing pod priorities are immutable. Each unique ready
Pod UID earns one point, including pods already ready when subscribing.
`ya plus balance` displays the account. `ya plus redeem --request-id RECEIPT 1`
exchanges a point for 100m of the base CPU budget, before demand pricing.
Repeating an ID and amount does not spend again. Redemption requires the owner
and an active subscription. Only the controller can change `yanetes-plus-ledger`.
The ledger survives disabling and process restarts; the CPU bonus only applies
while subscribed. Its capacity is 4096 unique pods. Plus is not enabled by default.
`ya logs POD` prints an advertisement to stderr for non-subscribers in enabled
namespaces, preserving application stdout. Ordinary `kubectl logs` is direct.

**Tracker, captcha and the museum.** Changes require a `QUEUE-123` ticket and
an entry approved by the policy owner. `ya apply -f FILE --ticket QUEUE-123`
stamps workload templates too. `ya helm --ticket QUEUE-123 install ...` uses a
post-renderer and validates the common ticket in Helm's stored manifest.
Controller-maintained events, routing and history do not require additional
tickets. Kubernetes RBAC still applies. Status subresources, namespace bootstrap
and namespace finalization remain operational.

Captcha uses a token bucket per namespace/account. Exceeding it returns HTTP
429; `ya captcha` supplies an arithmetic challenge and `ya captcha ANSWER`
opens an hour-long exemption for that identity. ServiceAccounts are included.
It is a reproducible local challenge, not the Yandex Cloud SmartCaptcha product.
Dry runs do not consume bucket capacity. State is process-local.
`ya museum on` rejects declaration writes and deletes while keeping reads and
status updates available; the owner can restore writes with `ya museum off`.

**Reorganization and client services.** Product versions `v1alpha1` and `v1`
share one identity through a conversion webhook: Taxi/Go, Beru/Market and
rides/trips are translated. `ya product NAME Taxi` and `ya rebrand NAME Market`
exercise those paths. A Kubernetes kind itself cannot differ between versions
of one CRD, so brands live in the resource's spec.

`ya split --to-kubeconfig FILE --to-context NAME --to-prefix PREFIX` copies
shared configuration to `PREFIX-ru` and `PREFIX-intl` and partitions workload
groups consistently. `ya sell ... --discount=0.5 --move` records the discount
and removes source declarations only after destination objects are verified,
with source UID/revision preconditions. Existing target objects are never
overwritten. Supported declarations are ConfigMaps, non-token Secrets,
ServiceAccounts, Deployments and Services. Running processes and volume data
are not transferred; this is not live migration or a transactional cutover.

Helm installs an announced, default-selected Elements Deployment;
`ya helm --elements=false ...` opts out. Alice recognizes a small rule-based
Russian command set with `--rudeness-level=0..10`. `ya nih` counts actual
component sources, `ya release CITY` checks the city sequence, and `ya bench TAG`
runs the benchmark harness with this client's explicit kubeconfig/context.

## Validation and boundaries

`go test -race ./cmd/ya ./pkg/superapp ./pkg/ranking ./pkg/yplanner` checks
identity/authorization, approvals, forged results, captcha isolation, proxy
routing, conversion, gates and independent model predictions. The live
`hack/superapp/check.py` phases are `search`, `controls`, `reorg`, `extras`,
`plus` and `combined`. They require fresh tags, preserve raw evidence, and retain their
namespaces for inspection. The reorganization phase targets the explicitly
selected second cluster. The workshop scenario enrolls worker `yx-3`.

These services are experimental and opt-in. The eight-screen retention flow is
excluded; `ya plus off` is immediate. A complete conformance run validates ordinary namespaces with the
webhooks installed; live feature checks validate the deliberately different
behavior of opted-in namespaces. Neither replaces the other.

## Live media

`hack/superapp/capture.py` saves unmodified command output and complete argv
provenance; `render.py` renders those transcripts as PNGs with Chrome.
`record.py` runs scripted live terminal demonstrations for `hiring`, `search`
and `plus`. Connection flags are omitted in the visible labels and retained
in its JSON provenance. Every response comes from the running cluster.

Run recordings after benchmarks. Prepare the fresh hiring/Plus namespaces
with `record.py --prepare`; the search recording uses the retained search
scenario. Both modes require explicit workshop kubeconfig, context, namespace,
clip, target namespace and output path. Preparation refuses an existing
namespace. Record the normal invocation with `asciinema record --headless
--output-format asciicast-v2 --window-size 120x36 --return --command 'COMMAND'
FILE.cast`. `bash hack/superapp/render-recording.sh FILE.cast` produces GIF
and MP4 versions with idle gaps capped at two seconds. The original cast
retains actual command timing. The hiring demonstration uses one-second
pauses between stages and the real Tank exercise.
