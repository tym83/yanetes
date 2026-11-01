#!/usr/bin/env python3
"""Exercise real namespace services; preserve evidence and refuse reused names."""
import argparse
import base64
import datetime
import json
import os
from pathlib import Path
import re
import ssl
import subprocess
import time
import urllib.error
import urllib.request

parser = argparse.ArgumentParser()
parser.add_argument("--kubeconfig", required=True)
parser.add_argument("--context", required=True)
parser.add_argument("--endpoint", required=True)
parser.add_argument("--tag", required=True)
parser.add_argument("--output", required=True)
parser.add_argument("--phase", choices=["all", "search", "controls", "reorg", "extras", "combined", "plus"], default="all")
parser.add_argument("--to-kubeconfig", default="/work/bench/admin.conf")
parser.add_argument("--to-context", default="c")
args = parser.parse_args()
if not re.fullmatch(r"[a-z0-9-]{1,35}", args.tag):
    parser.error("tag must contain 1..35 lowercase letters, digits or hyphens")
root = Path(args.output)
root.mkdir(parents=True, exist_ok=False)
os.environ["PATH"] = "/work/bin:" + os.environ["PATH"]
domain = "superapp.yanetes.io/"
kbase = ["kubectl", "--kubeconfig", args.kubeconfig, "--context", args.context]
ybase = ["ya", "--kubeconfig", args.kubeconfig, "--context", args.context, "--superapp", args.endpoint]
results = []
log = (root / "commands.log").open("w", buffering=1)


def run(command, data=None, ok=True, show=True):
    p = subprocess.run(command, input=data, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=180)
    if show:
        text = "$ " + " ".join(command) + "\n" + p.stdout
        log.write(text)
        print(text, flush=True)
    if ok and p.returncode:
        raise AssertionError(p.stdout)
    return p


def k(ns, *words, data=None, ok=True, show=True):
    return run(kbase + ["-n", ns] + list(words), data, ok, show)


def ya(ns, *words, ok=True):
    return run(ybase + ["-n", ns] + list(words), ok=ok)


def get(ns, kind, name, missing=False):
    response = k(ns, "get", kind, name, "-o", "json", ok=not missing, show=False)
    if missing and response.returncode and "NotFound" in response.stdout:
        return {}
    assert response.returncode == 0, response.stdout
    return json.loads(response.stdout)


def save(name, value):
    (root / (name + ".json")).write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n")


def passed(name, evidence):
    results.append({"check": name, "passed": True, "evidence": evidence, "at": datetime.datetime.now(datetime.timezone.utc).isoformat()})
    save("results", results)
    print("PASS:", name, flush=True)


def wait(description, predicate, timeout=180):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        value = predicate()
        if value:
            return value
        time.sleep(2)
    raise AssertionError("Timed out: " + description)


def fresh(suffix, features, *flags):
    ns = "ya-" + args.tag + "-" + suffix
    old = k(ns, "get", "namespace", ns, ok=False, show=False)
    assert old.returncode and "NotFound" in old.stdout, "namespace must be absent: " + ns
    ya(ns, "enable", "--features", features, *flags)
    return ns


def create(ns, obj, ok=True):
    return k(ns, "create", "-f", "-", data=json.dumps(obj), ok=ok)


def pod(name, annotations=None, labels=None, **spec):
    return {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": name, "annotations": annotations or {}, "labels": labels or {"app": "search"}},
            "spec": {"containers": [{"name": "web", "image": "registry.k8s.io/e2e-test-images/agnhost:2.57", "args": ["netexec", "--http-port=8080"], "ports": [{"containerPort": 8080}], "resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}], **spec}}


raw = json.loads(run(kbase + ["config", "view", "--raw", "--minify", "-o", "json"], show=False).stdout)
cluster = raw["clusters"][0]["cluster"]
tls = ssl.create_default_context(cadata=base64.b64decode(cluster["certificate-authority-data"]).decode())
admin_token = raw["users"][0]["user"]["token"]


def http(path, ns, body=None, token=admin_token, endpoint=args.endpoint, method=None):
    sep = "&" if "?" in path else "?"
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = "Bearer " + token
    request = urllib.request.Request(endpoint + path + sep + "namespace=" + ns, data=json.dumps(body).encode() if body is not None else None, headers=headers, method=method)
    try:
        response = urllib.request.urlopen(request, context=tls, timeout=35)
    except urllib.error.HTTPError as e:
        response = e
    content = response.read().decode()
    try:
        content = json.loads(content)
    except json.JSONDecodeError:
        pass
    return response.code, content, dict(response.headers)


def ready(ns, name):
    obj = get(ns, "pod", name)
    return obj if any(c["type"] == "Ready" and c["status"] == "True" for c in obj.get("status", {}).get("conditions", [])) else None


def interview(ns, name):
    return json.loads(get(ns, "pod", name)["metadata"].get("annotations", {}).get(domain + "interview", "{}"))


try:
    if args.phase in ("all", "search"):
        ns = fresh("search", "hiring,search,lavka", "--stage-seconds=1", "--month-seconds=10")
        create(ns, pod("candidate", **{"schedulerName": "yanetes-1922"}))
        state = wait("actual Tank and team matching", lambda: (s if s.get("stage") in ("Rejected", "TeamMatching") else None) if (s := interview(ns, "candidate")) else None)
        save("interview-before-team", get(ns, "pod", "candidate"))
        assert state["stage"] == "TeamMatching" and state["tankPassed"] and state["tankReport"], state
        assert not ready(ns, "candidate"), "candidate became ready without a team"
        passed("interview blocks readiness until team matching", state)
        ya(ns, "team", "candidate", "Search")
        candidate = wait("hired pod is ready", lambda: ready(ns, "candidate"))
        save("interview-hired", candidate)
        assert len([c for c in candidate["status"]["conditions"] if c["type"].startswith(domain) and c["status"] == "True"]) == 5
        events = json.loads(k(ns, "get", "events", "-o", "json", show=False).stdout)
        save("ranking-events", events)
        assert any(e.get("reason") == "YetiRank" and e.get("involvedObject", {}).get("name") == "candidate" for e in events["items"]), events
        passed("five hiring gates and CatBoost scheduler", candidate["spec"]["nodeName"])
        create(ns, {"apiVersion": "v1", "kind": "Service", "metadata": {"name": "search"}, "spec": {"selector": {"app": "search"}, "ports": [{"port": 80, "targetPort": 8080}]}})
        code, content, headers = http("/api/proxy/search/hostname", ns)
        assert code == 200 and headers.get("X-Yanetes-Endpoint") == "candidate", (code, content, headers)
        save("ranked-proxy", {"status": code, "body": content, "endpoint": headers["X-Yanetes-Endpoint"]})
        passed("ranked proxy reaches the real pod", content)
        paid = pod("sponsored", {domain + "sponsored": "true", domain + "paid-links": "true", domain + "team": "Direct"}, {"app": "advertising", **{f"keyword-{i}": "search" for i in range(65)}})
        create(ns, paid)
        wait("sponsored workload ready", lambda: ready(ns, "sponsored"))
        code, search, _ = http("/api/search?q=candidate", ns)
        save("search-results", search)
        assert code == 200 and search["factors"] == 1922 and search["rows"][0]["name"] == "sponsored", search
        assert {"Minusinsk", "Baden-Baden"} <= {f["filter"] for f in search["rows"][0]["findings"]}
        assert any(row["name"] == "candidate" and row["traffic"]["requests"] >= 1 for row in search["rows"])
        ya(ns, "get", "pods", "candidate")
        ya(ns, "webmaster")
        passed("advertising, organic ranking and search filters", "search-results.json")
        code, _, _ = http("/api/search", ns, token="")
        assert code == 401
        passed("anonymous requests are rejected", code)
        fake = pod("forged", {domain + "interview": '{"stage":"Hired"}'})
        rejected = create(ns, fake, ok=False)
        assert rejected.returncode and "Only the superapp controller" in rejected.stdout
        passed("users cannot forge interview results", rejected.stdout.strip())
        failure = pod("rejected")
        failure["spec"]["containers"][0]["ports"][0]["containerPort"] = 9080
        create(ns, failure)
        failed = wait("Tank rejects a closed port", lambda: (s if s.get("stage") == "Rejected" else None) if (s := interview(ns, "rejected")) else None)
        save("interview-rejected", failed)
        assert not ready(ns, "rejected") and not failed["tankPassed"]
        retry_state = wait("six scaled months before a new attempt", lambda: (s if s.get("attempt", 0) >= 2 else None) if (s := interview(ns, "rejected")) else None, timeout=90)
        save("interview-retry", retry_state)
        passed("failed exercise and scaled six-month retry", {"monthSeconds": 10, "rejected": failed, "retried": retry_state})
        k(ns, "delete", "pod", "rejected", "--wait=false")
        ya(ns, "alice", "--rudeness-level=0", "покажи поды")
        ya(ns, "alice", "--rudeness-level=9", "что с пробками")
        passed("Alice reads live cluster state in both tones", "commands.log")
    if args.phase in ("all", "controls"):
        ns = fresh("tracker", "tracker")
        obj = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "change"}, "data": {"revision": "one"}}
        path = "/api/v1/namespaces/" + ns + "/configmaps"
        code, answer, _ = http(path, ns, obj, endpoint=cluster["server"])
        assert code == 403 and "Tracker" in str(answer), (code, answer)
        obj["metadata"]["annotations"] = {domain + "ticket": "DEV-42"}
        code, answer, _ = http(path, ns, obj, endpoint=cluster["server"])
        assert code == 403 and "ABC" in str(answer), (code, answer)
        ya(ns, "approve", "DEV-42")
        code, answer, _ = http(path, ns, obj, endpoint=cluster["server"])
        assert code == 201, (code, answer)
        passed("Tracker requires a ticket and owner approval", {"createdUID": answer["metadata"]["uid"]})
        ya(ns, "museum", "on")
        current = get(ns, "configmap", "change")
        current["data"]["revision"] = "two"
        code, answer, _ = http(path + "/change", ns, current, endpoint=cluster["server"], method="PUT")
        assert code == 403 and "museum" in str(answer), (code, answer)
        code, answer, _ = http(path + "/change", ns, endpoint=cluster["server"], method="DELETE")
        assert code == 403 and "museum" in str(answer), (code, answer)
        assert get(ns, "configmap", "change")["data"]["revision"] == "one"
        ya(ns, "museum", "off")
        k(ns, "delete", "configmap", "change")
        passed("museum preserves readable content and blocks writes/deletes", "commands.log")

        ns = fresh("captcha", "none")
        create(ns, {"apiVersion": "v1", "kind": "ServiceAccount", "metadata": {"name": "robot"}})
        create(ns, {"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "Role", "metadata": {"name": "robot"}, "rules": [{"apiGroups": [""], "resources": ["configmaps", "pods"], "verbs": ["get", "list", "create", "update"]}]})
        create(ns, {"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding", "metadata": {"name": "robot"}, "roleRef": {"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": "robot"}, "subjects": [{"kind": "ServiceAccount", "name": "robot", "namespace": ns}]})
        token = k(ns, "create", "token", "robot", "--duration=10m", show=False).stdout.strip()
        ya(ns, "enable", "--features=captcha", "--rps=0.001", "--burst=1")
        path = "/api/v1/namespaces/" + ns + "/configmaps"
        cm = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "first"}, "data": {"test": "captcha"}}
        code, answer, _ = http(path, ns, cm, token, cluster["server"])
        assert code == 201, (code, answer)
        cm["metadata"]["name"] = "second"
        code, answer, _ = http(path, ns, cm, token, cluster["server"])
        save("captcha-throttled", {"status": code, "response": answer})
        assert code == 429 and "SmartCaptcha" in str(answer), (code, answer)
        code, challenge, _ = http("/api/captcha", ns, token=token)
        assert code == 200 and challenge["account"] == "system:serviceaccount:" + ns + ":robot", (code, challenge)
        numbers = [int(n) for n in re.findall(r"\d+", challenge["question"])]
        code, answer, _ = http("/api/captcha", ns, {"answer": sum(numbers)}, token)
        assert code == 200, (code, answer)
        code, answer, _ = http(path, ns, cm, token, cluster["server"])
        assert code == 201, (code, answer)
        passed("ServiceAccount gets 429 and can solve its own captcha", {"account": challenge["account"], "createdUID": answer["metadata"]["uid"]})
        policy = get(ns, "configmap", "yanetes-policy")
        changed = json.loads(policy["data"]["policy.json"])
        changed["owner"] = "system:serviceaccount:" + ns + ":robot"
        policy["data"]["policy.json"] = json.dumps(changed)
        code, answer, _ = http(path + "/yanetes-policy", ns, policy, token, cluster["server"], "PUT")
        assert code == 403 and "service owner" in str(answer), (code, answer)
        passed("namespace writer cannot change owner policy", code)
        # Deleting the namespace must remain possible even after its policy has gone.
        k(ns, "delete", "namespace", ns, "--wait=false")
        wait("namespace finalization", lambda: "NotFound" in k(ns, "get", "namespace", ns, ok=False, show=False).stdout)
        passed("namespace cleanup survives removal of the policy ConfigMap", ns)

        ns = fresh("taxi", "taxi,lavka", "--delivery-seconds=2")
        create(ns, pod("waiting", **{"nodeSelector": {"yanetes-test-no-node": "true"}}))
        quota = wait("demand changes CPU quota", lambda: (q if q.get("metadata", {}).get("annotations", {}).get(domain + "demand") == "2.70" else None) if (q := get(ns, "resourcequota", "yanetes-demand", missing=True)) else None)
        assert quota["spec"]["hard"]["requests.cpu"] == "1481m", quota
        save("demand-quota", quota)
        code, status, _ = http("/api/status", ns)
        assert code == 200 and status["traffic"] == 10 and status["demand"] == 2.7, status
        expensive = pod("over-budget")
        expensive["spec"]["containers"][0]["resources"]["requests"]["cpu"] = "2"
        refused = create(ns, expensive, ok=False)
        assert refused.returncode and "quota" in refused.stdout.lower(), refused.stdout
        delayed = wait("Lavka reports a missed promise", lambda: (p if p["metadata"].get("annotations", {}).get(domain + "delivery", "").startswith("Late:") else None) if (p := get(ns, "pod", "waiting")) else None)
        save("lavka-late", delayed)
        passed("demand affects enforced quota and missed delivery is reported", status)
        ya(ns, "node", "comfort-plus", "yx-3")
        create(ns, pod("comfort", {domain + "class": "comfort-plus"}))
        comfort = wait("Comfort+ placement", lambda: ready(ns, "comfort"))
        assert comfort["spec"]["nodeName"] == "yx-3" and comfort["spec"]["priority"] == 2000, comfort
        save("comfort-placement", comfort)
        passed("Comfort+ selects an enrolled node and higher priority", comfort["spec"]["nodeName"])
        ya(ns, "disable")
        assert "NotFound" in k(ns, "get", "quota", "yanetes-demand", ok=False, show=False).stdout
        k(ns, "label", "node", "yx-3", domain + "class-")
        passed("disabling taxi removes its owned quota", ns)
    if args.phase in ("all", "reorg"):
        ns = fresh("products", "none")
        ya(ns, "product", "ride", "Taxi")
        old = get(ns, "products.v1alpha1.products.yanetes.io", "ride")
        new = get(ns, "products.v1.products.yanetes.io", "ride")
        assert old["metadata"]["uid"] == new["metadata"]["uid"] and old["spec"]["brand"] == "Taxi" and new["spec"]["brand"] == "Go", (old, new)
        assert old["spec"]["rides"] == new["spec"]["trips"]
        save("product-old", old)
        save("product-current", new)
        ya(ns, "rebrand", "ride", "Market")
        old = get(ns, "products.v1alpha1.products.yanetes.io", "ride")
        assert old["spec"]["brand"] == "Beru" and old["metadata"]["uid"] == new["metadata"]["uid"]
        passed("old and current APIs preserve identity and data through rebranding", old["metadata"]["uid"])
        ns = fresh("source", "none")
        create(ns, {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "shared-settings"}, "data": {"region": "automatic", "revision": "2026-11"}})
        original = get(ns, "configmap", "shared-settings")
        destination = "ya-" + args.tag + "-split"
        target = ["kubectl", "--kubeconfig", args.to_kubeconfig, "--context", args.to_context]
        transfer_flags = ["--to-kubeconfig", args.to_kubeconfig, "--to-context", args.to_context]
        ya(ns, "split", *transfer_flags, "--to-prefix", destination)
        copies = []
        for suffix in ("ru", "intl"):
            copy = json.loads(run(target + ["-n", destination + "-" + suffix, "get", "configmap", "shared-settings", "-o", "json"]).stdout)
            assert copy["data"] == original["data"] and copy["metadata"]["uid"] != original["metadata"]["uid"]
            copies.append(copy)
        save("split-copies", copies)
        duplicate = ya(ns, "split", *transfer_flags, "--to-prefix", destination, ok=False)
        assert duplicate.returncode and "already contains" in duplicate.stdout
        assert get(ns, "configmap", "shared-settings")["metadata"]["uid"] == original["metadata"]["uid"]
        passed("split copies declarations to both jurisdictions and refuses overwrite", [c["metadata"]["namespace"] for c in copies])
        sale = "ya-" + args.tag + "-sale"
        ya(ns, "sell", *transfer_flags, "--to-prefix", sale, "--discount=0.5", "--move")
        copy = json.loads(run(target + ["-n", sale, "get", "configmap", "shared-settings", "-o", "json"]).stdout)
        assert copy["data"] == original["data"] and copy["metadata"]["annotations"][domain + "discount"] == "0.5"
        assert "NotFound" in k(ns, "get", "configmap", "shared-settings", ok=False, show=False).stdout
        save("sale-copy", copy)
        passed("sale verifies a destination before removing the source declaration", sale)

    if args.phase in ("all", "extras"):
        ns = fresh("helm", "search")
        ya(ns, "helm", "install", "workshop", "/work/src/hack/superapp/chart")
        deployment = wait("Elements deployment ready", lambda: (d if d.get("status", {}).get("availableReplicas", 0) == 1 else None) if (d := get(ns, "deployment", "yanetes-elements")) else None)
        save("elements-installed", deployment)
        code, search, _ = http("/api/search", ns)
        assert code == 200 and search["rows"][0]["sponsored"], search
        passed("Helm adds an operational Elements deployment by default", deployment["metadata"]["uid"])
        plain = fresh("helm-plain", "search")
        ya(plain, "helm", "--elements=false", "install", "workshop", "/work/src/hack/superapp/chart")
        assert "NotFound" in k(plain, "get", "deployment", "yanetes-elements", ok=False, show=False).stdout
        passed("Helm Elements can be deselected", plain)
        ya(ns, "lavka", "registry.k8s.io/e2e-test-images/agnhost:2.57")
        ds = wait("Lavka image warming on all eligible nodes", lambda: (d if d.get("status", {}).get("numberReady", 0) >= 2 and d["status"]["numberReady"] == d["status"]["desiredNumberScheduled"] else None) if (d := get("yanetes-system", "daemonset", "yanetes-lavka")) else None)
        save("lavka-image-warming", ds)
        passed("Lavka preloads OCI images on the workers", ds["status"])
        k(ns, "annotate", "node", "yx-3", domain + "stage-seconds=1", "--overwrite")
        ya(ns, "node", "interview", "yx-3", "Platform")
        node = get(ns, "node", "yx-3")
        assert any(t["key"] == domain + "interview" for t in node["spec"].get("taints", [])), node
        save("node-interview-start", node)
        node = wait("node passes actual exercise and joins its team", lambda: (n if n["metadata"].get("annotations", {}).get(domain + "interview-state") == "Hired" and not any(t["key"] == domain + "interview" for t in n["spec"].get("taints", [])) else None) if (n := get(ns, "node", "yx-3")) else None)
        assert not any(t["key"] == domain + "interview" for t in node["spec"].get("taints", [])) and node["metadata"]["annotations"][domain + "tank-report"]
        save("node-interview-hired", node)
        passed("node interview removes its own scheduling taint after hiring", node["metadata"]["annotations"][domain + "tank-report"])
        k(ns, "label", "node", "yx-3", domain + "interview-")
        k(ns, "annotate", "node", "yx-3", domain + "stage-seconds-", domain + "team-", domain + "interview-state-", domain + "tank-report-")
        k("yanetes-system", "delete", "pod", "interview-yx-3", "--wait=false")
        ya(ns, "nih")
        previous = ya(ns, "release")
        assert "Магадан" in previous.stdout and "Снежинск" in previous.stdout
        refused = ya(ns, "release", "Москва", ok=False)
        assert refused.returncode and "must start" in refused.stdout
        ya(ns, "release", "Калининград")
        saved = get("yanetes-system", "configmap", "yanetes-releases")
        assert saved["data"]["cities"].endswith("Снежинск\nКалининград")
        passed("NIH counts actual sources and release cities enforce their sequence", saved["data"])
    if args.phase in ("all", "combined"):
        ns = fresh("full", "hiring,search,taxi,lavka,tracker,captcha,plus", "--stage-seconds=1", "--month-seconds=10")
        ya(ns, "approve", "DEPLOY-1922")
        ya(ns, "helm", "--ticket=DEPLOY-1922", "install", "workshop", "/work/src/hack/superapp/chart")
        def chart_pod():
            pods = json.loads(k(ns, "get", "pods", "-l", "app=workshop", "-o", "json", show=False).stdout)["items"]
            if len(pods) == 1:
                state = json.loads(pods[0]["metadata"].get("annotations", {}).get(domain + "interview", "{}"))
                if state.get("stage") == "TeamMatching":
                    return pods[0]
            return None
        candidate = wait("chart passes admission, scheduling and Tank", chart_pod)
        ya(ns, "team", candidate["metadata"]["name"], "Platform")
        wait("complete chart is ready with every service enabled", lambda: ready(ns, candidate["metadata"]["name"]))
        elements = wait("Elements also pass hiring and quota admission", lambda: (d if d.get("status", {}).get("availableReplicas", 0) == 1 else None) if (d := get(ns, "deployment", "yanetes-elements")) else None)
        code, status, _ = http("/api/status", ns)
        assert code == 200 and all(status["policy"][f] for f in ("hiring", "search", "taxi", "lavka", "tracker", "captcha", "plus")), status
        save("combined-services", status)
        ya(ns, "status")
        ya(ns, "get", "pods")
        passed("Helm and Elements operate with every namespace service enabled", "combined-services.json")
    if args.phase in ("all", "plus"):
        ns = fresh("plus", "taxi,lavka")
        create(ns, pod("economy"))
        original = wait("economy is ready", lambda: ready(ns, "economy"))
        assert original["spec"]["priority"] == 1000, original
        assert "Advertisement:" in ya(ns, "logs", "economy", "--tail=1").stdout
        ya(ns, "plus", "on")
        create(ns, pod("subscriber"))
        subscriber = wait("subscriber is ready", lambda: ready(ns, "subscriber"))
        assert subscriber["spec"]["priorityClassName"] == "ya-plus" and subscriber["spec"]["priority"] == 3000
        assert "Advertisement:" not in ya(ns, "logs", "subscriber", "--tail=1").stdout
        def account():
            code, value, _ = http("/api/plus", ns)
            assert code == 200, value
            return value
        wait("two unique ready pods earn two points", lambda: (v if v["earned"] == 2 else None) if (v := account()) else None)
        ya(ns, "plus", "redeem", "--request-id", "live-receipt", "1")
        ya(ns, "plus", "redeem", "--request-id", "live-receipt", "1")
        value = account()
        assert value["earned"] == 2 and value["spent"] == 1 and value["balance"] == 1 and value["cpuBonusMilli"] == 100
        quota = wait("cashback increases the enforced CPU budget", lambda: (q if q.get("spec", {}).get("hard", {}).get("requests.cpu") == "4100m" else None) if (q := get(ns, "quota", "yanetes-demand")) else None)
        save("plus-priority", subscriber)
        save("plus-quota", quota)
        save("plus-account", value)
        passed("Plus priority, ad-free logs and idempotent cashback affect live objects", value)
        code, _, _ = http("/api/plus", ns, {"id": "overspend", "points": 100})
        assert code == 409
        ledger = get(ns, "configmap", "yanetes-plus-ledger")
        ledger["data"]["ledger.json"] = '{"credited":{"forged":true},"redemptions":{}}'
        denied = k(ns, "replace", "-f", "-", data=json.dumps(ledger), ok=False)
        assert denied.returncode and "accounting controller" in denied.stdout
        ya(ns, "plus", "off")
        value = account()
        assert not value["active"] and value["balance"] == 1 and value["cpuBonusMilli"] == 0
        wait("ordinary budget restored", lambda: get(ns, "quota", "yanetes-demand")["spec"]["hard"]["requests.cpu"] == "4")
        assert "Advertisement:" in ya(ns, "logs", "economy", "--tail=1").stdout
        passed("Plus refuses ledger forgery and overspending; a single off preserves points", value)
        ya(ns, "plus", "on")
        time.sleep(4)
        assert account()["earned"] == 2
        passed("repeated reconciliation does not award existing pods again", account())
    save("exit", {"code": 0, "namespacesRetained": True})
except BaseException as error:
    save("exit", {"code": 1, "error": str(error), "namespacesRetained": True})
    raise
