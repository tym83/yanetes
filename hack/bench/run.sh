#!/bin/sh
# Run in the builder: sh run.sh KUBECONFIG CONTEXT UNIQUE_TAG.
# Requires an empty KWOK population. Stops its own KWOK process on every exit;
# keeps objects for inspection and deliberately never deletes unrelated data.
set -eu
CONF=$1
CONTEXT=$2
TAG=$3
case "$TAG" in ''|*[!a-z0-9-]*) echo 'TAG must contain only lowercase letters, digits and hyphens' >&2; exit 2;; esac
[ "${#TAG}" -le 57 ] || { echo 'TAG is too long for a namespace' >&2; exit 2; }
NODES=${NODES:-30001}
PODS=${PODS:-10000}
SETTLE=${SETTLE:-180}
NS=bench-$TAG
DIR=/work/bench/$TAG
TOOLS=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
export PATH=/work/bin:$PATH
mkdir "$DIR"
KWOK_PID=''
finish() {
  status=$?
  trap - EXIT HUP INT TERM
  if [ -n "$KWOK_PID" ]; then
    kill "$KWOK_PID" 2>/dev/null || true
    wait "$KWOK_PID" 2>/dev/null || true
  fi
  rm -f "$DIR/kwok.kubeconfig"
  echo "$status" > "$DIR/exit-code"
  exit "$status"
}
trap finish EXIT
trap 'exit 130' HUP INT TERM
k() { kubectl --kubeconfig "$CONF" --context "$CONTEXT" --request-timeout=300s "$@"; }
observe() { python3 "$TOOLS/observe.py" --kubeconfig "$CONF" --context "$CONTEXT" --namespace "$NS" --nodes "$NODES" --pods "$PODS" "$@"; }
measure() {
  name=$1
  shift
  mark "$name-start"
  perf -kubeconfig "$CONF" -context "$CONTEXT" -json "$@" > "$DIR/$name.json"
  mark "$name-end"
  cat "$DIR/$name.json"
}
now() { python3 -c 'import time; print(time.time())'; }
mark() { printf '{"event":"%s","at":%s}\n' "$1" "$(now)" >> "$DIR/timeline.jsonl"; }

mark run-start
{
  date -u +%FT%TZ
  printf 'tag=%s context=%s namespace=%s nodes=%s pods=%s settle=%s\n' "$TAG" "$CONTEXT" "$NS" "$NODES" "$PODS" "$SETTLE"
  sha256sum /work/bin/perf /work/bin/kwok "$TOOLS/run.sh" "$TOOLS/observe.py" /work/perf/all.yaml
  k get --raw /version
  kwok --version
  kubectl --kubeconfig "$CONF" --context "$CONTEXT" version --client -o json
} > "$DIR/build.txt"
k create namespace "$NS" > "$DIR/namespace.txt"
k label namespace "$NS" app.kubernetes.io/managed-by=yanetes-bench >/dev/null
observe empty > "$DIR/preflight.json"
measure create-nodes nodes "$NODES"

cp /work/perf/all.yaml "$DIR/kwok.yaml"
# KWOK has no context flag. Keep a private, single-context copy only while it runs.
(umask 077; k config view --minify --raw > "$DIR/kwok.kubeconfig")
START=$(now)
kwok --kubeconfig "$DIR/kwok.kubeconfig" -c "$DIR/kwok.yaml" \
  --manage-nodes-with-annotation-selector=kwok.x-k8s.io/node=fake --v=ERROR > "$DIR/kwok.log" 2>&1 &
KWOK_PID=$!
echo "$KWOK_PID" > "$DIR/kwok.pid"
sleep 2
kill -0 "$KWOK_PID"
observe --start "$START" ready > "$DIR/ready.json"
cat "$DIR/ready.json"
mark settle-start
sleep "$SETTLE"
mark settle-end
kill -0 "$KWOK_PID"
observe leases > "$DIR/leases.json"
cat "$DIR/leases.json"
observe ready > "$DIR/ready-after-settle.json"

for i in 1 2; do
  START=$(now)
  k get nodes -l type=kwok --no-headers > "$DIR/table-$i.txt"
  python3 - "$START" "$DIR/table-$i.txt" "$NODES" > "$DIR/table-$i.json" <<'PY'
import json, sys, time
elapsed = time.time() - float(sys.argv[1])
count = len(open(sys.argv[2]).readlines())
assert count == int(sys.argv[3]), (count, sys.argv[3])
print(json.dumps({"scenario": "kubectl table", "count": count, "seconds": elapsed}))
PY
done

# Keep first requests apart from repeats: encoding caches affect the result.
for format in json protobuf; do
  measure lists-$format-first -format "$format" -namespace "$NS" -expected-nodes "$NODES" -expected-pods 0 -workers 1 lists 1
  for i in 1 2 3; do
    measure lists-$format-$i -format "$format" -namespace "$NS" -expected-nodes "$NODES" -expected-pods 0 -workers 4 lists 8
  done
done

START=$(now)
measure create-pods pods "$PODS" "$NS"
observe --start "$START" running > "$DIR/running.json"
cat "$DIR/running.json"
mark all-running
python3 - "$DIR" <<'PY'
import glob, json, sys
for path in glob.glob(sys.argv[1] + '/lists-*.json'):
    value = json.load(open(path))
    expected = 'application/json' if value['format'] == 'json' else 'application/vnd.kubernetes.protobuf'
    assert value['failed'] == 0, path
    assert set(value['response_content_types']) == {expected}, (path, value['response_content_types'])
    assert sum(value['response_content_types'].values()) == value['count'] * 2, path
PY
date -u +%FT%TZ > "$DIR/completed-at"
mark run-end
