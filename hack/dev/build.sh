#!/bin/bash
# Syncs and builds everything in the builder: yapi with its unit tests,
# then nanny, yplanner and the perf tool. Deploy with
# hack/workshop/control-plane.sh yx-1 restart.
set -euo pipefail
D=$(dirname "$0")
"$D/sync.sh"
"$D/k.sh" exec builder -c cxx -- sh -ec 'cd /work/build/yapi; cmake --build . -j16; ./yapi_unittest --gtest_brief=1'
"$D/k.sh" exec builder -c go -- sh -ec '
  cd /work/src
  go test ./...
  St=/work/e2e/src/kubernetes/staging/src/k8s.io
  go run ./hack/protohints /work/proto "$St/api=k8s.io.api" "$St/apimachinery=k8s.io.apimachinery" \
    "$St/apiextensions-apiserver=k8s.io.apiextensions_apiserver" "$St/kube-aggregator=k8s.io.kube_aggregator"
  go build -o /work/bin/nanny ./cmd/nanny
  go build -o /work/bin/yplanner ./cmd/yplanner
  go build -o /work/bin/perf ./hack/perf
  go build -o /work/bin/ya ./cmd/ya
  go build -o /work/bin/superapp ./cmd/superapp
  echo go ok'
