#!/usr/bin/env python3
"""Run scripted terminal demonstrations against the live workshop cluster.

Use asciinema to record stdout. Command labels omit configured connection
flags; the provenance file retains every actual argv, response and timestamp.
No response is precomputed, and preparation refuses existing demo namespaces.
"""
import argparse
import datetime
import json
from pathlib import Path
import shlex
import subprocess
import sys
import time

p = argparse.ArgumentParser()
p.add_argument("--kubeconfig", required=True)
p.add_argument("--context", required=True)
p.add_argument("--workshop-namespace", required=True)
p.add_argument("--clip", choices=["hiring", "search", "plus"], required=True)
p.add_argument("--namespace", required=True)
p.add_argument("--output", type=Path, required=True)
p.add_argument("--prepare", action="store_true")
a = p.parse_args()
outer = ["kubectl", "--kubeconfig", a.kubeconfig, "--context", a.context, "-n", a.workshop_namespace,
         "exec", "builder", "-c", "cxx", "--", "env", "PATH=/work/bin:/usr/local/bin:/usr/bin:/bin"]
k = ["/work/bin/kubectl", "--kubeconfig", "/work/run/admin.conf", "--context", "ya", "-n", a.namespace]
y = ["/work/bin/ya", "--kubeconfig", "/work/run/admin.conf", "--context", "ya",
     "--superapp", "https://10.244.0.155:7443", "-n", a.namespace]
entries = []
assert not a.output.exists(), "refusing to overwrite provenance"
if a.clip != "search":
    assert a.namespace == "ya-video-" + a.clip
else:
    assert a.namespace == "ya-live3-search"


def now():
    return datetime.datetime.now(datetime.timezone.utc).isoformat()


def save():
    a.output.write_text(json.dumps({"clip": a.clip, "namespace": a.namespace,
                                   "mode": "prepare" if a.prepare else "scripted live terminal",
                                   "connectionFlagsOmittedInLabels": True, "commands": entries},
                                  ensure_ascii=False, indent=2) + "\n")


def run(command, label=None, expected=(0,), visible=True):
    if visible:
        print("\n\033[1;36m$ " + (label or shlex.join(command)) + "\033[0m", flush=True)
        time.sleep(.7)
    at = now()
    process = subprocess.Popen(outer + command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    chunks = []
    # Stream output as it arrives so the cast retains actual timing.
    while True:
        data = process.stdout.read1(4096)
        if not data:
            break
        chunks.append(data)
        if visible:
            sys.stdout.buffer.write(data)
            sys.stdout.buffer.flush()
    code = process.wait(timeout=120)
    value = b"".join(chunks).decode(errors="replace")
    entries.append({"argv": outer + command, "label": label, "startedAt": at, "finishedAt": now(),
                    "exitCode": code, "visible": visible, "output": value})
    save()
    assert code in expected, f"command failed: exit {code}"
    if visible:
        time.sleep(2)
    return value


def kubectl(*args, **kwargs):
    return run(k + list(args), "kubectl " + shlex.join(args), **kwargs)


def ya(*args, **kwargs):
    return run(y + list(args), "ya " + shlex.join(args), **kwargs)


manifest_dir = "/work/superapp/video"
if a.prepare:
    assert a.clip != "search", "search uses the existing live example"
    absent = kubectl("get", "namespace", a.namespace, "--ignore-not-found", "-o", "json", visible=False)
    assert not absent.strip(), "namespace must be absent"
    features = "hiring,lavka" if a.clip == "hiring" else "taxi,lavka"
    ya("enable", "--features", features, "--stage-seconds=1", visible=False)
    pod = {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": "candidate" if a.clip == "hiring" else "subscriber"},
           "spec": {"containers": [{"name": "web", "image": "registry.k8s.io/e2e-test-images/agnhost:2.57",
                                     "args": ["netexec", "--http-port=8080"], "ports": [{"containerPort": 8080}],
                                     "resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}]}}
    name = "candidate.json" if a.clip == "hiring" else "subscriber.json"
    payload = "from pathlib import Path; p=Path(" + repr(manifest_dir) + "); p.mkdir(exist_ok=True); (p/" + repr(name) + ").write_text(" + repr(json.dumps(pod)) + ")"
    run(["python3", "-c", payload], visible=False)
    if a.clip == "plus":
        pod["metadata"]["name"] = "economy"
        payload = "from pathlib import Path; Path(" + repr(manifest_dir + "/economy.json") + ").write_text(" + repr(json.dumps(pod)) + ")"
        run(["python3", "-c", payload], visible=False)
        kubectl("create", "-f", manifest_dir + "/economy.json", visible=False)
        kubectl("wait", "--for=condition=Ready", "pod/economy", "--timeout=90s", visible=False)
    print("Prepared", a.clip, a.namespace)
    sys.exit(0)

print("\033[2J\033[HЯnetes · live cluster · " + a.clip + "\nNamespace: " + a.namespace + "\n" + now(), flush=True)
if a.clip == "hiring":
    kubectl("create", "-f", manifest_dir + "/candidate.json")
    kubectl("wait", "--for=condition=superapp.yanetes.io/Architecture", "pod/candidate", "--timeout=90s")
    kubectl("get", "pod", "candidate", "-o", "wide")
    status = ya("status")
    assert "TeamMatching" in status, "candidate has not finished its technical interviews"
    ya("team", "candidate", "Search")
    kubectl("wait", "--for=condition=Ready", "pod/candidate", "--timeout=90s")
    kubectl("get", "pod", "candidate", "-o", "wide")
    assert "Hired" in ya("status")
elif a.clip == "search":
    ya("get", "pods")
    assert "candidate" in ya("proxy", "search/hostname")
    webmaster = ya("webmaster")
    assert all(word in webmaster for word in ("Minusinsk", "Baden-Baden", "AGS", "Platon Shchukin"))
else:
    assert "Advertisement:" in ya("logs", "economy", "--tail=1")
    ya("plus", "on")
    kubectl("create", "-f", manifest_dir + "/subscriber.json")
    kubectl("wait", "--for=condition=Ready", "pod/subscriber", "--timeout=90s")
    time.sleep(3)
    kubectl("get", "pods", "-o", "custom-columns=NAME:.metadata.name,CLASS:.spec.priorityClassName,PRIORITY:.spec.priority")
    assert "Earned: 2 points" in ya("plus", "balance")
    for _ in range(2):
        value = ya("plus", "redeem", "--request-id=video-cpu-1", "1")
        assert "Spent: 1 points" in value and "Balance: 1 points" in value
    quota = kubectl("get", "resourcequota", "yanetes-demand", "-o", "custom-columns=NAME:.metadata.name,CPU:.spec.hard.requests\\.cpu")
    assert "4100m" in quota
    assert "Advertisement:" not in ya("logs", "subscriber", "--tail=1")
    ya("plus", "off")
    assert "Advertisement:" in ya("logs", "economy", "--tail=1")
    ya("plus", "on")
    assert "Balance: 1 points" in ya("plus", "balance")
time.sleep(3)
