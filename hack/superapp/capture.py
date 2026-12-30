#!/usr/bin/env python3
"""Capture current cluster output verbatim; no synthetic terminal responses."""
import argparse
import datetime
import json
from pathlib import Path
import subprocess

p = argparse.ArgumentParser()
p.add_argument("--kubeconfig", required=True)
p.add_argument("--context", required=True)
p.add_argument("--endpoint", required=True)
p.add_argument("--search-namespace", required=True)
p.add_argument("--combined-namespace", required=True)
p.add_argument("--product-namespace", required=True)
p.add_argument("--plus-namespace")
p.add_argument("--output", required=True)
a = p.parse_args()
root = Path(a.output)
root.mkdir(parents=True, exist_ok=False)
k = ["/work/bin/kubectl", "--kubeconfig", a.kubeconfig, "--context", a.context]
y = ["/work/bin/ya", "--kubeconfig", a.kubeconfig, "--context", a.context, "--superapp", a.endpoint]
captures = {
    "yanetes-cluster": [("kubectl get nodes", k + ["get", "nodes"]), ("ya nih", y + ["nih"])],
    "yanetes-hiring": [("ya status", y + ["-n", a.combined_namespace, "status"]),
                         ("kubectl get pods -o wide", k + ["-n", a.search_namespace, "get", "pods", "-o", "wide"])],
    "yanetes-search": [("ya proxy search/hostname", y + ["-n", a.search_namespace, "proxy", "search/hostname"]),
                        ("ya webmaster", y + ["-n", a.search_namespace, "webmaster"])],
    "yanetes-rebranding": [
        ("kubectl get products.v1alpha1.products.yanetes.io", k + ["-n", a.product_namespace, "get", "products.v1alpha1.products.yanetes.io", "-o", "custom-columns=NAME:.metadata.name,BRAND:.spec.brand,UID:.metadata.uid,RIDES:.spec.rides"]),
        ("kubectl get products.v1.products.yanetes.io", k + ["-n", a.product_namespace, "get", "products.v1.products.yanetes.io", "-o", "custom-columns=NAME:.metadata.name,BRAND:.spec.brand,UID:.metadata.uid,TRIPS:.spec.trips"]),
        ("ya release", y + ["release"]),
    ],
}
if a.plus_namespace:
    captures["yanetes-plus"] = [
        ("ya plus balance", y + ["-n", a.plus_namespace, "plus", "balance"]),
        ("kubectl get pods -o custom-columns=NAME,CLASS,PRIORITY", k + ["-n", a.plus_namespace, "get", "pods", "-o", "custom-columns=NAME:.metadata.name,CLASS:.spec.priorityClassName,PRIORITY:.spec.priority"]),
        ("kubectl get resourcequota yanetes-demand -o custom-columns=NAME,CPU", k + ["-n", a.plus_namespace, "get", "resourcequota", "yanetes-demand", "-o", "custom-columns=NAME:.metadata.name,CPU:.spec.hard.requests\\.cpu"]),
    ]
provenance = []
for name, commands in captures.items():
    now = datetime.datetime.now(datetime.timezone.utc).isoformat()
    chunks = [f"# Live cluster · {now}\n"]
    for label, command in commands:
        result = subprocess.run(command, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=120)
        provenance.append({"image": name, "argv": command, "at": now, "exitCode": result.returncode, "output": result.stdout})
        if result.returncode:
            raise SystemExit(result.stdout)
        chunks.append("$ " + label + "\n" + result.stdout.rstrip() + "\n")
    (root / (name + ".txt")).write_text("\n".join(chunks))
(root / "yanetes-screenshot-provenance.json").write_text(json.dumps(provenance, ensure_ascii=False, indent=2) + "\n")
