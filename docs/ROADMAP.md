# Implementation and publication plan

[Русская версия](ROADMAP.ru.md)

Updated 2026-11-01 after reviewing the initial design, history, sources and
the running stand. This is the current scope; `design.ru.md` is the original
proposal, not a description of implemented behaviour.

## Accepted scope

Build all the overlays below. Do not implement the eight-screen subscription
cancellation flow. Keep the normal Kubernetes API usable: overlays are
enabled explicitly for a namespace or for resources owned by the experiment.
Their effects must be observable in Kubernetes objects, admission decisions,
controller actions or client output, with a live example for each feature.

| Area | Required behaviour | Status |
|---|---|---|
| Plus | Subscriber priority, persistent cashback points, redemption into quota, advertisements in client logs for non-subscribers; immediate off | Implemented; live checks and restart recovery passed |
| Hiring | Interview stages, readiness gates, a real Tank exercise, team matching, rejection and a scaled six-month retry period | Implemented; live checks passed |
| Search | CatBoost ranking; Minusinsk, Baden-Baden and AGS; Webmaster explanations signed by Platon Shchukin | Implemented; live checks passed |
| Search UI | Sponsored results and a special result above ordinary pods | Implemented; live checks passed |
| Taxi | Demand coefficient affecting quotas/priority, Comfort+ node class | Implemented; live checks passed |
| Traffic and Lavka | A 0–10 traffic score, a measurable fifteen-minute start promise, image pre-pulling | Implemented; live checks passed |
| Captcha | A reproducible 429 challenge, including service-account callers, and a way to solve it | Implemented; live checks passed |
| Alice | Rule-based cluster commands and adjustable rudeness, without an external language model | Implemented; live checks passed |
| Tracker and ownership | Ticket and responsible-person approval enforced on opted-in mutations | Implemented; live checks passed |
| Reorganizations | Resource rebranding, migration/splitting between clusters, a read-only museum | Implemented; live checks passed |
| Elements | An explicitly advertised, default-selected addition during chart installation | Implemented; live checks passed |
| NIH and releases | Component rationale and source-line counts; a checked city-name sequence | Implemented; live checks passed |
| Superapp | A `ya` CLI bringing these functions and a reproducible `ya bench` together | Implemented; live checks passed |
| Ranking profile | A concrete 1,922-feature profile, with provenance and actual scoring | Implemented; live checks passed |

Every row needs behaviour tests and a live stand demonstration. A label or
decorative message alone does not establish that a controller feature works.
Clock acceleration must be recorded in demonstrations of long waiting periods.

## Execution and evidence

1. Repair the benchmark harness before collecting another comparison: existing
   objects must fail creation, request errors and readiness timeouts must fail
   the run, and JSON/protobuf must be measured separately. Preserve raw reports,
   actual response content types and sizes, versions, hashes and resource limits.
2. Implement the overlays and CLI, with independent tests for their decisions
   and failure paths. Deployment is reversible and explicitly scoped.
3. Run live acceptance scenarios, including rejected requests, retries and
   reversals. Verify ordinary namespaces are unaffected. If API, admission or
   controllers are touched, repeat the complete upstream conformance suite.
4. Repeat the paired 30,001-node/10,000-pod benchmark after the final changes.
   Separate ordinary operation from enabled overlays. Record CPU and memory,
   the difference in `managedFields`, and that KWOK simulates nodes and pods.
5. Capture actual terminal/browser output from the running cluster. Save commands
   and transcripts beside the evidence; do not manufacture successful output.
6. Write the Russian article using the local Gachinetes, Assnetes and Kyvernetria
   articles, confirmed by the owner as the reference versions. Explain Yandex's
   public engineering choices and our corresponding implementations. Verify the
   primary sources used for factual claims before writing.

The article is a human, connected account of a real distribution: motivations,
implementation, failures, measurements and limitations. Recognition comes from
specific details and behaviour, without explaining jokes, marking punchlines or
repeating a section template. The narrator treats the distribution seriously.
Final user-facing article and screenshots go directly into `~/Downloads`.

The delivery completed the six steps above: all accepted services, full
462/462 conformance on the final runtime, a fresh paired benchmark, six PNG
captures, three terminal recordings rendered as GIF/MP4, and the Russian
article. Artifacts are in `~/Downloads/yanetes-article.{md,html}` and
`~/Downloads/yanetes-evidence.zip`; command/source provenance is retained.
The only excluded service flow is the eight-screen Plus cancellation.

## What the audit established

- The core is implemented and the latest full conformance run is 462/462 on
  `9d633a5` (r19 + s12), after all services and Plus. This does not imply every upstream feature exists.
- Storage uses a transactional event table and a watch cache, not the originally
  proposed YDB changefeed. Built-in defaults/validation are partly handwritten,
  rather than entirely generated from OpenAPI.
- Apply merges objects, but does not implement field ownership. Authentication
  accepts bearer tokens; x509 client authentication and kubelet CSR bootstrap
  from the first plan are not implemented. Nodes use provisioned static tokens.
- The controller list does not include every kube-controller-manager controller
  (for example HPA, persistent-volume binding and certificate signing).
- The standard scheduler uses filters, sampling and least-allocated scoring;
  the optional `yanetes-1922` profile uses the implemented CatBoost model.
- The old performance table mixed builds and included an unsupported 7.7 s
  pod-creation claim. It has been replaced by the successful final pair
  `up-final1` / `ya-final1`; see [BENCHMARK.md](BENCHMARK.md) and the stored JSON.
  The final results include slower operations and the higher YDB memory cost.
- The initial proposal also mentioned CI, an etcd_proxy storage comparison and
  Porto. These remain separate engineering work; successful conformance does
  not mark them done. Scaling to 100,000+ simulated nodes remains a later goal.

Publication and a switch of repository visibility remain separate from writing
the article. Show the final README to the owner before publication, as recorded
in the handoff.
