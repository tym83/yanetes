#!/usr/bin/env bash
# Installs the chart into a kind cluster with KubeVirt, as INSTALL.md does, and
# checks what a tenant gets: a control plane that keeps its objects, workers
# that run pods, and the namespace services.
#
#   cluster.sh <directory with control-plane.tar.zst and superapp.tar.zst>
#
# Needs /dev/kvm, docker, kind, kubectl, helm, 12 GiB of memory and a Linux host
# whose routing table it may change. Meant for a machine of GitHub Actions.
set -euo pipefail

images=$(cd "$1" && pwd)
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
apps=$here/../repos/yanetes/packages/apps
work=$(mktemp -d)
export KUBECONFIG=$work/kind.conf
name=yanetes-test space=tenant-demo
host() { kubectl --context "kind-$name" -n "$space" "$@"; }
ya() { kubectl --kubeconfig "$work/demo.conf" --context yanetes "$@"; }
say() { printf '\n== %s\n' "$*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
until_ok() { # seconds what command...
	local end=$((SECONDS + $1)) what=$2
	shift 2
	until "$@" >"$work/last" 2>&1; do
		((SECONDS < end)) || { cat "$work/last" >&2; fail "$what"; }
		sleep 5
	done
	echo "ok: $what (${SECONDS}s)"
}
evidence() {
	local code=$?
	[ "$code" = 0 ] && return
	set +e
	say "what there was when it failed"
	host get pods,svc,vmi -o wide
	host describe pods | tail -60
	host logs deploy/demo -c yapi --tail=30 | cut -c1-400
	host logs deploy/demo -c addons --tail=30
	host logs deploy/demo -c nanny --tail=30
	for vm in demo-worker-0 demo-worker-1; do host logs -l "vm.kubevirt.io/name=$vm" -c guest-console-log --tail=60; done
	ya get nodes,pods -A -o wide
	ya get events -A | tail -40
	exit "$code"
}
trap evidence EXIT

say "a cluster with Calico and KubeVirt"
kind create cluster --name "$name" --config "$here/kind.yaml"
kubectl apply -f https://raw.githubusercontent.com/projectcalico/calico/v3.31.0/manifests/calico.yaml >/dev/null
kubectl wait --for=condition=Ready node --all --timeout=5m
kubectl apply --server-side -f https://github.com/kubevirt/kubevirt/releases/download/v1.10.0/kubevirt-operator.yaml >/dev/null
kubectl apply -f https://github.com/kubevirt/kubevirt/releases/download/v1.10.0/kubevirt-cr.yaml >/dev/null
zstd -dq "$images/control-plane.tar.zst" -o "$work/image.tar"
kind load image-archive "$work/image.tar" --name "$name"
rm "$work/image.tar"
kubectl -n kubevirt wait kubevirt/kubevirt --for=condition=Available --timeout=15m
# The pods and the machines are reachable from here, for ssh.
sudo ip route replace 10.244.0.0/16 via "$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$name-control-plane")"

say "an ordered cluster"
ssh-keygen -q -t ed25519 -N '' -f "$work/key"
kubectl create namespace "$space"
cat >"$work/values.yaml" <<YAML
workers: {replicas: 2, cores: 2, cpuLimit: "2", memory: 2Gi, memoryRequest: 1Gi}
storageClass: standard
sshKeys: ["$(cat "$work/key.pub")"]
YAML
helm install demo "$apps/yanetes" -n "$space" -f "$work/values.yaml" >/dev/null
host rollout status deploy/demo --timeout=5m
host get secret demo-admin-kubeconfig -o go-template='{{index .data "admin.svc" | base64decode}}' >"$work/demo.conf"
sudo ip route replace "$(host get svc demo -o jsonpath='{.spec.clusterIP}')" via "$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$name-control-plane")"
kubectl --kubeconfig "$work/demo.conf" config set-cluster yanetes --server "https://$(host get svc demo -o jsonpath='{.spec.clusterIP}'):6443" --tls-server-name "demo.$space.svc" >/dev/null
ya version
ya get --raw /openapi/v3 >"$work/index"
grep -q apis/apps/v1 "$work/index" || fail "the API publishes no schemas, so kubectl apply does not work"
two_ready() { [ "$(ya get nodes --no-headers | grep -c ' Ready ')" = 2 ]; }
until_ok 1200 "two workers are Ready" two_ready
ya get nodes -o wide
until_ok 300 "CoreDNS runs" ya -n kube-system rollout status deploy/coredns --timeout=5s

say "pods"
ya apply -f "$here/web.yaml"
until_ok 300 "two replicas run" ya rollout status deploy/web --timeout=5s
[ "$(ya get pods -l app=web -o jsonpath='{.items[*].spec.nodeName}' | tr ' ' '\n' | sort -u | wc -l)" = 2 ] || fail "the replicas share a node"
until_ok 120 "the client runs" ya wait --for=condition=Ready pod/client --timeout=5s
for _ in $(seq 6); do ya exec client -- wget -qO- -T 5 http://web.default.svc.cluster.local/hostname; echo; done | sort | uniq -c | tee "$work/names"
[ "$(grep -c web- "$work/names")" -ge 1 ] || fail "the Service does not answer"
ya logs deploy/web --tail=2
ya exec client -- wget -qO- -T 5 https://example.org >/dev/null || fail "no way out of the cluster"
(ya port-forward deploy/web 18080:8080 >/dev/null 2>&1 & echo $! >"$work/forward")
until_ok 30 "port-forward reaches a pod" curl -fsS http://127.0.0.1:18080/hostname
kill "$(cat "$work/forward")"

say "what INSTALL.md and the README say does not work"
if ya --request-timeout=20s get --raw /api/v1/namespaces/default/services/http:web:80/proxy/hostname; then fail "the API server reaches pods now: change the documents"; fi
[ "$(ya auth can-i get secrets -A --as system:node:demo-worker-0 --as-group system:nodes)" = yes ] || fail "a node may not read Secrets any more: change the README"

say "the kubelet"
host logs -l vm.kubevirt.io/name=demo-worker-0 -c guest-console-log --tail=-1 >"$work/console"
grep -m1 yanetes-node-setup "$work/console" || fail "the console does not show the installation"
node=$(ya get nodes -o jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}')
code=$(curl -sk -o /dev/null -w '%{http_code}' "https://$node:10250/pods")
[ "$code" = 401 ] || fail "the kubelet answers $code to a stranger"
echo "ok: it refuses a stranger with 401"

say "fewer workers"
before=$(host get pods -l yanetes.io/role=control-plane -o name)
helm upgrade demo "$apps/yanetes" -n "$space" -f "$work/values.yaml" --set workers.replicas=1 >/dev/null
until_ok 120 "the second machine is gone" bash -c "! kubectl --context kind-$name -n $space get vmi demo-worker-1"
[ "$(host get pods -l yanetes.io/role=control-plane -o name)" = "$before" ] || fail "scaling the workers restarted the control plane"
not_ready() { ya get node demo-worker-1 --no-headers | grep -q NotReady; }
until_ok 180 "its node is NotReady" not_ready
ya delete node demo-worker-1
# The two of them may not share a node, so one is left and one waits.
until_ok 600 "one replica runs and the other waits" bash -c "[ \"\$(kubectl --kubeconfig $work/demo.conf get pods -l app=web --no-headers | awk '{print \$3}' | sort | xargs)\" = 'Pending Running' ]"
ya scale deploy/web --replicas=1

say "the control plane is replaced"
host delete "$before" --wait >/dev/null
host rollout status deploy/demo --timeout=5m
ya get deploy web
until_ok 120 "pods still run" ya rollout status deploy/web --timeout=5s

say "the namespace services"
# Branch builds are in no registry, so the image goes to the worker by ssh.
address=$(host get vmi demo-worker-0 -o jsonpath='{.status.interfaces[0].ipAddress}')
on_worker=(ssh -i "$work/key" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR "ubuntu@$address")
zstd -dcq "$images/superapp.tar.zst" | "${on_worker[@]}" sudo /usr/local/bin/ctr -n k8s.io images import - >/dev/null
helm upgrade demo "$apps/yanetes" -n "$space" -f "$work/values.yaml" --set workers.replicas=1,superapp=true >/dev/null
host rollout status deploy/demo --timeout=5m
until_ok 300 "superapp runs" ya -n yanetes-system rollout status deploy/superapp --timeout=5s
zstd -dcq "$images/control-plane.tar.zst" | docker load >/dev/null
id=$(docker create ghcr.io/tym83/yanetes/control-plane:dev)
docker cp "$id:/usr/local/bin/ya" "$work/ya" && docker rm "$id" >/dev/null
(ya -n yanetes-system port-forward deploy/superapp 17443:7443 >/dev/null 2>&1 & echo $! >"$work/forward")
until_ok 30 "its port is forwarded" curl -fsSk https://127.0.0.1:17443/healthz
app=("$work/ya" --kubeconfig "$work/demo.conf" --context yanetes --superapp https://localhost:17443 -n shop)
ya create namespace shop
"${app[@]}" enable --features=hiring,tracker,search --stage-seconds=1
ya -n shop create deployment web --image=registry.k8s.io/e2e-test-images/agnhost:2.57 --port=8080 -- /agnhost netexec --http-port=8080 2>"$work/refusal" && fail "a change without a ticket was accepted"
cat "$work/refusal"
grep -q Tracker "$work/refusal" || fail "it was refused for another reason"
"${app[@]}" approve SHOP-7
sed 's/^  name: candidate/&\n  annotations: {superapp.yanetes.io\/ticket: SHOP-7}/' "$here/candidate.yaml" | ya -n shop apply -f -
matching() { ya -n shop get pod candidate -o jsonpath='{.metadata.annotations.superapp\.yanetes\.io/interview}' | grep -q TeamMatching; }
until_ok 240 "Yandex Tank has passed the pod" matching
"${app[@]}" team candidate search
until_ok 60 "the pod is hired and Ready" ya -n shop wait --for=condition=Ready pod/candidate --timeout=5s
"${app[@]}" status
"${app[@]}" get pods
ya create namespace plain
"$work/ya" --kubeconfig "$work/demo.conf" --superapp https://localhost:17443 -n plain enable --features=search
"$work/ya" --kubeconfig "$work/demo.conf" --superapp https://localhost:17443 -n plain status
kill "$(cat "$work/forward")"

say "removal"
helm uninstall demo -n "$space" >/dev/null
until_ok 120 "nothing runs any more" bash -c "[ -z \"\$(kubectl --context kind-$name -n $space get pods,vmi --no-headers 2>/dev/null)\" ]"
host get all,secret,cm,pvc
trap - EXIT
say "everything held"
