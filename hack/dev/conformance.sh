#!/usr/bin/env bash
# Run both conformance suites synchronously in the builder and retain exit codes.
set -euo pipefail
PARALLEL=${1:?parallel run tag required}
SERIAL=${2:?serial run tag required}
COMMIT=${COMMIT:?source commit required}
CONF=${TEST_KUBECONFIG:-/work/run/admin.conf}
cd /work/e2e
export PATH=/work/bin:$PATH
for tag in "$PARALLEL" "$SERIAL"; do
  [[ "$tag" =~ ^[a-z0-9-]+$ ]] || { echo 'invalid run tag' >&2; exit 2; }
  [[ ! -e "$tag" ]] || { echo "refusing to overwrite $tag" >&2; exit 1; }
done
if pgrep -f '^(kubernetes/test/bin/ginkgo|/work/e2e/kubernetes/test/bin/e2e.test) ' >/dev/null; then
  echo 'another test suite is running' >&2
  exit 1
fi
mkdir full-conformance.lock
trap 'rmdir /work/e2e/full-conformance.lock' EXIT
run_suite() {
  local tag=$1 nodes=$2 focus=$3 skip=$4
  local dir="/work/e2e/$tag"
  mkdir "$dir"
  {
    printf 'commit: %s\n' "$COMMIT"
    date -u +%FT%TZ
    sha256sum /work/out/cp/bin/yapi /work/bin/nanny /work/bin/yplanner /work/bin/superapp /work/bin/ya
  } > "$dir/build.txt"
  echo "Starting $tag at $(date -u +%FT%TZ)"
  local result=0
  kubernetes/test/bin/ginkgo --nodes="$nodes" --timeout=4h --output-interceptor-mode=none \
    --output-dir="$dir" --junit-report=junit.xml --no-color \
    kubernetes/test/bin/e2e.test -- --kubeconfig="$CONF" --provider=skeleton \
    --ginkgo.focus="$focus" --ginkgo.skip="$skip" --report-dir="$dir" > "$dir/run.log" 2>&1 || result=$?
  printf '%s\n' "$result" > "$dir/exit-code"
  echo "Finished $tag: exit=$result at $(date -u +%FT%TZ)"
  tail -n 8 "$dir/run.log"
  return "$result"
}
parallel_result=0
serial_result=0
run_suite "$PARALLEL" 8 '\[Conformance\]' '\[Serial\]|\[Disruptive\]' || parallel_result=$?
run_suite "$SERIAL" 1 '\[Conformance\].*\[Serial\]|\[Serial\].*\[Conformance\]' 'NONE' || serial_result=$?
exit $((parallel_result != 0 || serial_result != 0))
