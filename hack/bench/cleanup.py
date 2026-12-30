#!/usr/bin/env python3
"""Remove only synthetic objects proven to belong to a completed benchmark."""
import argparse
import base64
import concurrent.futures
import datetime
import json
from pathlib import Path
import ssl
import subprocess
import urllib.error
import urllib.parse
import urllib.request

p = argparse.ArgumentParser()
p.add_argument("--kubeconfig", required=True)
p.add_argument("--context", required=True)
p.add_argument("--run", type=Path, required=True)
a = p.parse_args()
tag = a.run.name
namespace = "bench-" + tag
k = ["/work/bin/kubectl", "--kubeconfig", a.kubeconfig, "--context", a.context]


def get(*args):
    return json.loads(subprocess.check_output(k + ["get", *args, "-o", "json"]))


def read(name):
    return json.loads((a.run / name).read_text())


assert (a.run / "exit-code").read_text().strip() == "0", "run must have succeeded"
assert read("preflight.json")["empty"] is True
assert read("preflight.json")["old_kwok_leases"] == 0
timeline = {row["event"]: row["at"] for row in map(json.loads, (a.run / "timeline.jsonl").read_text().splitlines())}
start, end = timeline["run-start"], timeline["run-end"]
nodes_count = read("create-nodes.json")["count"]
pods_count = read("create-pods.json")["count"]


def created_in_run(item):
    at = datetime.datetime.fromisoformat(item["metadata"]["creationTimestamp"].replace("Z", "+00:00")).timestamp()
    assert start - 5 <= at <= end + 5, item["metadata"]["name"]


ns = get("namespace", namespace)
assert ns["metadata"]["labels"].get("app.kubernetes.io/managed-by") == "yanetes-bench"
created_in_run(ns)
nodes = get("nodes", "-l", "type=kwok", "--chunk-size=0")["items"]
pods = get("pods", "-n", namespace, "--chunk-size=0")["items"]
assert {x["metadata"]["name"] for x in nodes} == {f"kwok-{i:05d}" for i in range(nodes_count)}
assert {x["metadata"]["name"] for x in pods} == {f"perf-{i:07d}" for i in range(pods_count)}
for node in nodes:
    created_in_run(node)
    assert node["metadata"]["annotations"].get("kwok.x-k8s.io/node") == "fake"
for pod in pods:
    created_in_run(pod)
    assert pod["metadata"]["labels"].get("app") == "perf"
    assert pod["spec"]["nodeSelector"] == {"type": "kwok"}
node_uids = {x["metadata"]["name"]: x["metadata"]["uid"] for x in nodes}
leases = [x for x in get("leases", "-n", "kube-node-lease", "--chunk-size=0")["items"]
          if x["metadata"]["name"] in node_uids]
for lease in leases:
    created_in_run(lease)
    assert any(o["kind"] == "Node" and o["uid"] == node_uids[lease["metadata"]["name"]]
               for o in lease["metadata"].get("ownerReferences", []))

# Preserve the inspected UIDs before any mutation. Never delete a namespace.
groups = [("pods", f"/api/v1/namespaces/{namespace}/pods/", pods),
          ("nodes", "/api/v1/nodes/", nodes),
          ("leases", "/apis/coordination.k8s.io/v1/namespaces/kube-node-lease/leases/", leases)]
inventory = {kind: [{"name": x["metadata"]["name"], "uid": x["metadata"]["uid"]} for x in items]
             for kind, _, items in groups}
with (a.run / "cleanup-inventory.json").open("x") as f:
    json.dump(inventory, f, indent=2)

config = json.loads(subprocess.check_output(k + ["config", "view", "--minify", "--raw", "-o", "json"]))
cluster = config["clusters"][0]["cluster"]
user = config["users"][0]["user"]
assert user.get("token"), "this workshop helper requires the configured bearer token"
context = ssl.create_default_context()
if cluster.get("insecure-skip-tls-verify"):
    context.check_hostname = False
    context.verify_mode = ssl.CERT_NONE
elif cluster.get("certificate-authority-data"):
    context.load_verify_locations(cadata=base64.b64decode(cluster["certificate-authority-data"]).decode())
elif cluster.get("certificate-authority"):
    context.load_verify_locations(cafile=cluster["certificate-authority"])


def remove(entry):
    prefix, item, is_pod = entry
    metadata = item["metadata"]
    options = {"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": {"uid": metadata["uid"]}}
    if is_pod:
        options["gracePeriodSeconds"] = 0
    request = urllib.request.Request(cluster["server"].rstrip("/") + prefix + urllib.parse.quote(metadata["name"], safe=""),
                                     data=json.dumps(options).encode(), method="DELETE",
                                     headers={"Authorization": "Bearer " + user["token"], "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(request, context=context, timeout=90) as response:
            response.read()
    except urllib.error.HTTPError as error:
        if error.code != 404:  # The garbage collector can remove owned leases first.
            raise RuntimeError(f"delete {metadata['name']}: HTTP {error.code}") from None
    return metadata["name"]


receipt = {"tag": tag, "namespaceRetained": True, "uidPreconditions": True, "deleted": {}}
for kind, prefix, items in groups:
    with concurrent.futures.ThreadPoolExecutor(max_workers=32) as pool:
        count = sum(1 for _ in pool.map(remove, ((prefix, item, kind == "pods") for item in items)))
    receipt["deleted"][kind] = count
    print(f"Removed {count} owned {kind}", flush=True)
(a.run / "cleanup.json").write_text(json.dumps(receipt, indent=2) + "\n")
