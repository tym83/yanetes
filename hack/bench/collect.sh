#!/bin/sh
# Read cgroup v2 counters once per second. Run inside the VM or storage container.
# Usage: collect.sh SECONDS NAME=/sys/fs/cgroup/PATH [NAME=PATH ...]
# stdout is JSONL; CPU is cumulative microseconds, memory includes file cache.
set -eu
duration=$1
shift
[ "$#" -gt 0 ] || exit 2
case "$duration" in ''|*[!0-9]*) exit 2;; esac
for item do
  name=${item%%=*}
  path=${item#*=}
  case "$name" in ''|*[!a-zA-Z0-9_-]*) exit 2;; esac
  test -r "$path/cpu.stat"
  test -r "$path/memory.current"
done
trap 'exit 0' INT TERM
end=$(( $(date +%s) + duration ))
while [ "$(date +%s)" -le "$end" ]; do
  at=$(date +%s.%N)
  for item do
    name=${item%%=*}
    path=${item#*=}
    memory=$(cat "$path/memory.current")
    awk -v at="$at" -v name="$name" -v memory="$memory" '
      $1 == "usage_usec" { cpu=$2 }
      $1 == "throttled_usec" { throttled=$2 }
      END {
        if (cpu == "") exit 1;
        printf "{\"at\":%.9f,\"name\":\"%s\",\"cpu_usec\":%.0f,\"memory_bytes\":%.0f,\"throttled_usec\":%.0f}\n", at,name,cpu,memory,throttled
      }
    ' "$path/cpu.stat"
  done
  sleep 1
done
