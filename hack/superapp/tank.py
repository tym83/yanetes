#!/usr/bin/env python3
"""Run an actual Yandex Tank HTTP exercise and judge its raw request report."""
import ipaddress
import json
import os
import signal
from pathlib import Path
import subprocess
import sys
import tempfile

address, port, uid = sys.argv[1:]
ip = ipaddress.ip_address(address)
if not (ip.is_private or ip.is_loopback) or not 1 <= int(port) <= 65535:
    raise SystemExit("interviews require a cluster IP and a valid container port")
root = Path(os.environ.get("YANETES_TANK_REPORTS", "/var/lib/yanetes-superapp/tank"))
root.mkdir(parents=True, exist_ok=True)
directory = Path(tempfile.mkdtemp(prefix="interview-" + uid[:8] + "-", dir=root))
(directory / "ammo.txt").write_text("/\n")
configuration = {
    "core": {"artifacts_base_dir": str(directory / "artifacts"), "lock_dir": str(directory)},
    "phantom": {"enabled": False, "package": "yandextank.plugins.Phantom"},
    "bfg": {"enabled": True, "package": "yandextank.plugins.Bfg", "address": f"{address}:{port}",
            "gun_type": "http", "gun_config": {"base_address": f"http://{address}:{port}"},
            "ammo_type": "caseline", "ammofile": str(directory / "ammo.txt"),
            "instances": 2, "load_profile": {"load_type": "rps", "schedule": "const(3,3s)"}},
    "telegraf": {"enabled": False, "package": "yandextank.plugins.Telegraf"},
    "console": {"enabled": False, "package": "yandextank.plugins.Console"},
    "json_report": {"enabled": True, "package": "yandextank.plugins.JsonReport"},
}
(directory / "load.yaml").write_text(json.dumps(configuration, indent=2))
try:
    with (directory / "run.log").open("w") as log:
        run = subprocess.Popen([os.environ.get("TANK_BIN", "yandex-tank"), "--no-rc", "-c", str(directory / "load.yaml")],
                               cwd=directory, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
        try:
            run.wait(timeout=65)
        except subprocess.TimeoutExpired:
            os.killpg(run.pid, signal.SIGKILL)
            run.wait()
            raise
    rows = []
    for path in directory.rglob("*bfgout*.log"):
        for line in path.read_text().splitlines():
            fields = line.split("\t")
            if len(fields) >= 12:
                rows.append(fields)
    errors = sum(int(row[-2]) != 0 or not 200 <= int(row[-1]) < 400 or float(row[2]) > 1_000_000 for row in rows)
    result = {"passed": run.returncode == 0 and len(rows) >= 9 and errors == 0,
              "requests": len(rows), "errors": errors, "report": str(directory), "exitCode": run.returncode}
    if not result["passed"]:
        result["error"] = "Tank requires 9 successful responses, each within 1 second; inspect the saved raw report"
except Exception as error:
    result = {"passed": False, "requests": 0, "errors": 1, "report": str(directory), "error": str(error)}
(directory / "result.json").write_text(json.dumps(result, indent=2) + "\n")
print(json.dumps(result))
