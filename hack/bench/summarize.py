#!/usr/bin/env python3
"""Build a comparison from successful raw runs and timestamped cgroup samples."""
import argparse
import csv
import json
from pathlib import Path
import statistics

p = argparse.ArgumentParser()
p.add_argument("--upstream", type=Path, required=True)
p.add_argument("--yanetes", type=Path, required=True)
p.add_argument("--output", type=Path, required=True)
a = p.parse_args()


def read(path):
    return json.loads(path.read_text())


def counters(path, begin, end):
    groups = {}
    for line in path.read_text().splitlines():
        row = json.loads(line)
        if begin <= row["at"] <= end:
            groups.setdefault(row["name"], []).append(row)
    assert groups, f"no resource samples in {path}"
    result = {}
    for name, rows in groups.items():
        rows.sort(key=lambda v: v["at"])
        first, last = rows[0], rows[-1]
        seconds = last["at"] - first["at"]
        assert seconds > 1 and first["at"] - begin < 4 and end - last["at"] < 4, (path, name, "incomplete sampling")
        assert last["cpu_usec"] >= first["cpu_usec"], "process restarted during measurement"
        result[name] = {
            "samples": len(rows), "sampled_seconds": seconds,
            "cpu_seconds": (last["cpu_usec"] - first["cpu_usec"]) / 1e6,
            "average_cpu_cores": (last["cpu_usec"] - first["cpu_usec"]) / seconds / 1e6,
            "maximum_memory_mib": max(r["memory_bytes"] for r in rows) / 2**20,
            "median_memory_mib": statistics.median(r["memory_bytes"] for r in rows) / 2**20,
            "throttled_seconds": (last["throttled_usec"] - first["throttled_usec"]) / 1e6,
        }
    # A simultaneous sum, not the sum of unrelated component peaks.
    buckets = {}
    for rows in groups.values():
        for row in rows:
            buckets.setdefault(row["at"], {})[row["name"]] = row["memory_bytes"]
    complete = [sum(v.values()) / 2**20 for v in buckets.values() if len(v) == len(groups)]
    return {"components": result,
            "total_cpu_seconds": sum(v["cpu_seconds"] for v in result.values()),
            "total_average_cpu_cores": sum(v["average_cpu_cores"] for v in result.values()),
            "maximum_combined_memory_mib": max(complete),
            "median_combined_memory_mib": statistics.median(complete)}


def report(root):
    assert (root / "exit-code").read_text().strip() == "0", root
    assert (root / "preflight.json").exists()
    times = {r["event"]: r["at"] for r in map(json.loads, (root / "timeline.jsonl").read_text().splitlines())}
    result = {"tag": root.name, "build": (root / "build.txt").read_text(), "timeline": times,
              "preflight": read(root / "preflight.json")}
    for name in ("create-nodes", "create-pods", "ready", "ready-after-settle", "running", "leases", "table-1", "table-2"):
        result[name] = read(root / (name + ".json"))
    for name in ("create-nodes", "create-pods"):
        assert result[name]["failed"] == 0
    assert result["create-nodes"]["count"] == result["ready"]["count"] == result["ready-after-settle"]["count"]
    assert result["create-pods"]["count"] == result["running"]["count"]
    for fmt in ("json", "protobuf"):
        expected = "application/json" if fmt == "json" else "application/vnd.kubernetes.protobuf"
        first = read(root / f"lists-{fmt}-first.json")
        repeats = [read(root / f"lists-{fmt}-{i}.json") for i in (1, 2, 3)]
        for value in [first] + repeats:
            assert value["failed"] == 0 and set(value["response_content_types"]) == {expected}
            assert sum(value["response_content_types"].values()) == 2 * value["count"]
        result["lists-" + fmt] = {
            "first": first, "repeats": repeats,
            "median_batch_seconds": statistics.median(v["seconds"] for v in repeats),
            "batch_range_seconds": [min(v["seconds"] for v in repeats), max(v["seconds"] for v in repeats)],
            "median_bytes_per_pair": statistics.median(v["response_bytes"] / v["count"] for v in repeats),
        }
    for source in ("control-plane", "storage"):
        result[source] = counters(root / (source + ".jsonl"), times["run-start"], times["run-end"])
        result[source + "-settled"] = counters(root / (source + ".jsonl"), max(times["settle-start"], times["settle-end"] - 30), times["settle-end"])
    return result


up, ya = report(a.upstream), report(a.yanetes)
assert up["create-nodes"]["count"] == ya["create-nodes"]["count"]
assert up["create-pods"]["count"] == ya["create-pods"]["count"]
output = {"upstream": up, "yanetes": ya,
          "notes": {"lists": "One pair is a node LIST and an empty pod LIST; repeated batches contain 8 pairs, 4 workers, 3 repeats. Compression disabled.",
                    "memory": "cgroup memory.current includes page cache; maximum of one-second samples, not RSS or the kernel lifetime peak.",
                    "cpu": "CPU time delta / elapsed wall time. Settled window is the last 30 seconds of the 180-second pause."}}
a.output.with_suffix(".json").write_text(json.dumps(output, ensure_ascii=False, indent=2) + "\n")
rows = []


def row(label, unit, getter):
    rows.append([label, unit, getter(up), getter(ya)])


row("Create nodes", "s", lambda r: r["create-nodes"]["seconds"])
row("All nodes Ready after KWOK starts", "s", lambda r: r["ready"]["seconds"])
row("Lease age p99 at list completion", "s", lambda r: r["leases"]["age_seconds"]["p99"])
row("kubectl node table, median of 2", "s", lambda r: statistics.median(r[f"table-{i}"]["seconds"] for i in (1, 2)))
for fmt in ("json", "protobuf"):
    row(f"{fmt} first LIST pair", "s", lambda r, f=fmt: r["lists-" + f]["first"]["seconds"])
    row(f"{fmt} 8 LIST pairs, median of 3", "s", lambda r, f=fmt: r["lists-" + f]["median_batch_seconds"])
    row(f"{fmt} response bytes per LIST pair", "MiB", lambda r, f=fmt: r["lists-" + f]["median_bytes_per_pair"] / 2**20)
row("Create pods", "s", lambda r: r["create-pods"]["seconds"])
row("All pods Running from creation start", "s", lambda r: r["running"]["seconds"])
for src in ("control-plane", "storage"):
    row(src + " CPU time, whole run", "CPU-s", lambda r, s=src: r[s]["total_cpu_seconds"])
    row(src + " mean CPU, whole run", "cores", lambda r, s=src: r[s]["total_average_cpu_cores"])
    row(src + " maximum sampled memory", "MiB", lambda r, s=src: r[s]["maximum_combined_memory_mib"])
    row(src + " settled mean CPU", "cores", lambda r, s=src: r[s + "-settled"]["total_average_cpu_cores"])
    row(src + " settled median memory", "MiB", lambda r, s=src: r[s + "-settled"]["median_combined_memory_mib"])
with a.output.with_suffix(".csv").open("w") as stream:
    writer = csv.writer(stream)
    writer.writerow(["metric", "unit", "upstream", "yanetes"])
    writer.writerows(rows)
markdown = ["| Measurement | Unit | Upstream | Яnetes |", "|---|---|---:|---:|"]
markdown += [f"| {label} | {unit} | {u:.3f} | {y:.3f} |" for label, unit, u, y in rows]
a.output.with_suffix(".md").write_text("\n".join(markdown) + "\n")
print("\n".join(markdown))
