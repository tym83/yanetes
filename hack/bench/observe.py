#!/usr/bin/env python3
"""Measure completion from API objects and fail incomplete benchmark runs."""
import argparse
import datetime
import json
import subprocess
import time


def percentile(values, fraction):
    return sorted(values)[min(len(values) - 1, int(len(values) * fraction))]


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--kubeconfig", required=True)
    p.add_argument("--context", required=True)
    p.add_argument("--namespace", required=True)
    p.add_argument("--nodes", type=int, required=True)
    p.add_argument("--pods", type=int, required=True)
    p.add_argument("--timeout", type=int, default=1800)
    p.add_argument("--start", type=float)
    p.add_argument("action", choices=["empty", "ready", "running", "leases"])
    args = p.parse_args()
    command = ["/work/bin/kubectl", "--kubeconfig", args.kubeconfig,
               "--context", args.context, "--request-timeout=120s"]

    def get(*arguments):
        return json.loads(subprocess.check_output(command + ["get", *arguments, "-o", "json"]))

    if args.action == "empty":
        nodes = get("nodes", "-l", "type=kwok", "--chunk-size=0")["items"]
        if nodes:
            raise RuntimeError(f"{len(nodes)} KWOK nodes already exist; creation would not be comparable")
        pods = get("pods", "-n", args.namespace)["items"]
        if pods:
            raise RuntimeError("benchmark namespace is not empty")
        leases = get("leases", "-n", "kube-node-lease", "--chunk-size=0")["items"]
        stale = [item for item in leases if item["metadata"]["name"].startswith("kwok-")]
        if stale:
            raise RuntimeError(f"{len(stale)} old KWOK leases remain; wait for their cleanup before measuring")
        background_nodes = get("nodes", "--chunk-size=0")["items"]
        background_pods = get("pods", "-A", "--chunk-size=0")["items"]
        print(json.dumps({"empty": True, "old_kwok_leases": 0,
                          "background_nodes": len(background_nodes), "background_pods": len(background_pods)}))
        return

    if args.action == "leases":
        begin = time.time()
        leases = get("leases", "-n", "kube-node-lease", "--chunk-size=0")["items"]
        end = time.time()
        leases = [item for item in leases if item["metadata"]["name"].startswith("kwok-")]
        if len(leases) != args.nodes:
            raise RuntimeError(f"{len(leases)} leases, expected {args.nodes}")
        ages = [end - datetime.datetime.fromisoformat(item["spec"]["renewTime"].replace("Z", "+00:00")).timestamp()
                for item in leases]
        if min(ages) < -1:
            raise RuntimeError("lease times are in the future; check clock synchronization")
        print(json.dumps({"scenario": "lease ages at response completion", "count": len(ages),
                          "list_seconds": end - begin, "observed_at": end,
                          "age_seconds": {"p50": percentile(ages, .5), "p90": percentile(ages, .9),
                                          "p99": percentile(ages, .99), "max": max(ages)}}))
        return

    start = args.start or time.time()
    expected = args.nodes if args.action == "ready" else args.pods
    while True:
        if args.action == "ready":
            items = get("nodes", "-l", "type=kwok", "--chunk-size=0")["items"]
            complete = sum(any(c["type"] == "Ready" and c["status"] == "True"
                               for c in item.get("status", {}).get("conditions", [])) for item in items)
        else:
            items = get("pods", "-n", args.namespace, "--chunk-size=0")["items"]
            complete = sum(item.get("status", {}).get("phase") == "Running" for item in items)
        elapsed = time.time() - start
        if len(items) == expected and complete == expected:
            print(json.dumps({"scenario": args.action, "count": complete, "seconds": elapsed,
                              "poll_interval_seconds": 5}))
            return
        if elapsed > args.timeout:
            raise RuntimeError(f"{args.action}: {complete}/{expected} after {elapsed:.1f}s")
        time.sleep(5)


if __name__ == "__main__":
    main()
