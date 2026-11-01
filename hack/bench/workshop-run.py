#!/usr/bin/env python3
"""Collect a single workshop benchmark, its cgroups and its binary provenance.

Start only after conformance/builds have finished and optional overlays have
been disabled. This helper does not restart services or delete old resources.
"""
import argparse
import json
import os
from pathlib import Path
import re
import shlex
import signal
import subprocess
import sys
import time

p = argparse.ArgumentParser()
p.add_argument("--kubeconfig", required=True)
p.add_argument("--context", required=True)
p.add_argument("--namespace", required=True)
p.add_argument("--side", choices=["upstream", "yanetes"], required=True)
p.add_argument("--tag", required=True)
p.add_argument("--output", type=Path, required=True)
p.add_argument("--nodes", type=int, default=30001)
p.add_argument("--pods", type=int, default=10000)
p.add_argument("--settle", type=int, default=180)
a = p.parse_args()
if not re.fullmatch(r"[a-z0-9-]{1,57}", a.tag):
    p.error("invalid benchmark tag")
if min(a.nodes, a.pods, a.settle) < 1:
    p.error("nodes, pods and settle interval must be positive")
a.output.mkdir(parents=True, exist_ok=False)
here = Path(__file__).resolve().parent
upstream = a.side == "upstream"
vm = "yx-bench" if upstream else "yx-1"
storage = "etcd" if upstream else "ydb"
config, context = ("/work/bench/admin.conf", "c") if upstream else ("/work/run/admin.conf", "ya")
services = ["kube-apiserver", "kube-controller-manager", "kube-scheduler"] if upstream else ["yapi", "nanny", "yplanner"]
binary_dir = "/opt/bench" if upstream else "/opt/yandexnetes/current/bin"
k = ["kubectl", "--kubeconfig", a.kubeconfig, "--context", a.context, "-n", a.namespace]
ssh = ["virtctl", "--context", a.context, "-n", a.namespace, "ssh", "ubuntu@vmi/vm-instance-" + vm,
       "--local-ssh-opts=-o StrictHostKeyChecking=no", "--local-ssh-opts=-o UserKnownHostsFile=/dev/null",
       "--local-ssh-opts=-o LogLevel=ERROR", "-c"]
env = dict(os.environ, KUBECONFIG=a.kubeconfig)
snapshot = "systemctl show " + " ".join(services) + " -p Id -p MainPID -p NRestarts -p ActiveEnterTimestamp; sha256sum " + " ".join(binary_dir + "/" + s for s in services)


def provenance(name):
    with (a.output / name).open("w") as stream:
        subprocess.run(ssh + [snapshot], env=env, stdout=stream, check=True, timeout=45)
    selected = "{.metadata.uid} {.status.containerStatuses[*].containerID} {.status.containerStatuses[*].imageID} {.status.containerStatuses[*].restartCount}"
    with (a.output / ("storage-" + name)).open("w") as stream:
        subprocess.run(k + ["get", "pod", storage, "-o", "jsonpath=" + selected], stdout=stream, check=True, timeout=30)


provenance("processes-before.txt")
collectors = []
handles = []
try:
    out = (a.output / "control-plane.jsonl").open("w")
    errors = (a.output / "control-plane-collector.log").open("w")
    script = (here / "collect.sh").open("r")
    handles.extend([out, errors, script])
    command = "sh -s -- 3600 " + " ".join(s + "=/sys/fs/cgroup/system.slice/" + s + ".service" for s in services)
    collectors.append(subprocess.Popen(ssh + [command], env=env, stdin=script, stdout=out, stderr=errors, start_new_session=True))
    errors = (a.output / "storage-collector.log").open("w")
    handles.append(errors)
    collectors.append(subprocess.Popen([sys.executable, str(here / "collect-storage.py"), "--kubeconfig", a.kubeconfig,
                                        "--context", a.context, "--namespace", a.namespace, "--pod", storage,
                                        "--output", str(a.output / "storage.jsonl"), "--duration", "3600"],
                                       stderr=errors, start_new_session=True))
    deadline = time.monotonic() + 45
    while True:
        if any(proc.poll() is not None for proc in collectors):
            raise RuntimeError("a resource collector exited before the benchmark")
        if all((a.output / f).exists() and (a.output / f).stat().st_size for f in ("control-plane.jsonl", "storage.jsonl")):
            break
        if time.monotonic() > deadline:
            raise TimeoutError("resource collectors did not produce samples")
        time.sleep(1)
    print("Collectors ready; starting", a.side, a.tag, flush=True)
    remote = f"NODES={a.nodes} PODS={a.pods} SETTLE={a.settle} sh /work/src/hack/bench/run.sh " + " ".join(map(shlex.quote, [config, context, a.tag])) + " > /work/bench/" + a.tag + "-supervisor.log 2>&1"
    result = subprocess.run(k + ["exec", "builder", "-c", "go", "--", "sh", "-c", remote], timeout=3600)
    provenance("processes-after.txt")
    if (a.output / "processes-before.txt").read_text() != (a.output / "processes-after.txt").read_text():
        raise RuntimeError("control-plane processes or binaries changed during the run")
    if (a.output / "storage-processes-before.txt").read_text() != (a.output / "storage-processes-after.txt").read_text():
        raise RuntimeError("storage container restarted or changed during the run")
    # Fetch only this run's directory. Never export the temporary kubeconfig.
    archive = a.output / "raw.tgz"
    with archive.open("wb") as stream:
        subprocess.run(k + ["exec", "builder", "-c", "go", "--", "tar", "--exclude=kwok.kubeconfig",
                             "-C", "/work/bench/" + a.tag, "-czf", "-", "."], stdout=stream, check=True, timeout=120)
    subprocess.run(["tar", "-xzf", str(archive), "-C", str(a.output)], check=True)
    archive.unlink()
    (a.output / "collector-command.json").write_text(json.dumps({"side": a.side, "vm": vm, "storage": storage,
                                                               "namespace": a.namespace, "tag": a.tag,
                                                               "runtimeConfig": config, "runtimeContext": context}, indent=2) + "\n")
    if result.returncode:
        raise RuntimeError(f"benchmark failed: exit {result.returncode}; see saved raw files")
    if any(proc.poll() is not None for proc in collectors):
        raise RuntimeError("a resource collector stopped during the benchmark")
    print("Benchmark completed:", a.output, flush=True)
finally:
    for index, proc in reversed(list(enumerate(collectors))):
        if index == 0:
            # virtctl launches ssh and a port-forward child. Terminating only
            # virtctl leaves the stream running and the output file open.
            try:
                os.killpg(proc.pid, signal.SIGTERM)
            except ProcessLookupError:
                pass
        if proc.poll() is None:
            if index != 0:
                proc.terminate()
            try:
                proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                os.killpg(proc.pid, signal.SIGKILL)
                proc.wait(timeout=5)
    for handle in handles:
        handle.close()
