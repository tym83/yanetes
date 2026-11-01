#!/usr/bin/env python3
"""Sample a minimal storage container over one kubectl exec stream."""
import argparse
import json
from pathlib import Path
import select
import signal
import subprocess
import time

p = argparse.ArgumentParser()
p.add_argument("--kubeconfig", required=True)
p.add_argument("--context", required=True)
p.add_argument("--namespace", required=True)
p.add_argument("--pod", required=True)
p.add_argument("--output", type=Path, required=True)
p.add_argument("--duration", type=int, default=1800)
a = p.parse_args()
# The etcd image has a shell but no cat, awk, date or sleep. All reads here
# use shell builtins; the client supplies the sampling clock.
script = """while read -r request; do
cpu=; throttled=0
while read -r key value; do
case "$key" in usage_usec) cpu=$value;; throttled_usec) throttled=$value;; esac
done < /sys/fs/cgroup/cpu.stat
read -r memory < /sys/fs/cgroup/memory.current
printf '%s %s %s\\n' "$cpu" "$memory" "$throttled"
done"""
command = ["kubectl", "--kubeconfig", a.kubeconfig, "--context", a.context,
           "-n", a.namespace, "exec", "-i", a.pod, "--", "sh", "-c", script]
proc = subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                        text=True, bufsize=1)
stopping = False


def stop(*_):
    global stopping
    stopping = True


signal.signal(signal.SIGTERM, stop)
signal.signal(signal.SIGINT, stop)
try:
    end = time.monotonic() + a.duration
    with a.output.open("x") as stream:
        while not stopping and time.monotonic() < end:
            start = time.time()
            proc.stdin.write("sample\n")
            proc.stdin.flush()
            if not select.select([proc.stdout], [], [], 15)[0]:
                raise TimeoutError("cgroup sample timed out")
            values = proc.stdout.readline().split()
            if len(values) != 3:
                raise RuntimeError(f"invalid cgroup sample: {values}")
            finish = time.time()
            stream.write(json.dumps({"at": (start + finish) / 2, "name": a.pod,
                                     "cpu_usec": int(values[0]), "memory_bytes": int(values[1]),
                                     "throttled_usec": int(values[2]),
                                     "round_trip_seconds": finish - start}) + "\n")
            stream.flush()
            time.sleep(max(0, 1 - (finish - start)))
finally:
    proc.stdin.close()
    try:
        proc.wait(timeout=10)
    except subprocess.TimeoutExpired:
        proc.terminate()
        proc.wait(timeout=10)
