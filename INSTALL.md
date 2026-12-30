# Install Яnetes

[Русская версия](INSTALL.ru.md)

Яnetes is a Kubernetes whose API server, controllers and scheduler are written
from scratch: the API server in C++ with its objects in YDB, the rest in Go. The
nodes run the usual kubelet and containerd. It is a research prototype. You
cannot add it to a cluster that runs already; every way on this page creates a
new cluster beside it.

## What you will get

| Application | What it does | Cozystack | Any Kubernetes | Your own computer |
| --- | --- | --- | --- | --- |
| Яnetes | A control plane in one pod with a kubeconfig, and, if you want, workers on virtual machines | yes | yes, with Helm; workers need KubeVirt | yes, in kind, without workers |
| Яnetes Handbook | The documentation as a site | yes | yes, with Helm | yes, in kind |
| Яnetes Lab | Five exercises in the browser | yes | yes, with Helm | yes, in kind |
| Яnetes Workbench | The three above in one order | yes | no, it uses Flux and the catalog of Cozystack; install the charts | no |
| `ya` | The client for the namespace services | no, it is a program | no, it is a program | yes, on Linux and macOS |

**A cluster without workers runs no pods.** It accepts Deployments, creates their
pods, and leaves them `Pending`. That is enough to try the API, the controllers
and the scheduler. To run something, order workers.

The control plane needs an amd64 node, because its image exists for nothing
else. The handbook and the lab also run on arm64.

## In Cozystack

[Cozystack](https://cozystack.io) is a platform for building clouds. Its
administrator connects catalogs of applications, and its tenants order from
them.

### Prerequisites

- Cozystack 1.7.1 or later. Earlier versions cannot connect a catalog this way.
- To connect the catalog, a kubeconfig of the platform's administrator. To order
  from it, the kubeconfig of a tenant, or the role `super-admin` in it. The role
  `admin` covers only the applications that come with Cozystack.
- For the control plane, 230m of CPU and 880 MiB of memory in the tenant's quota
  of requests, and 2.75 CPUs and 3 GiB in its quota of limits. The handbook and
  the lab need 16 MiB each.
- For workers, virtualization: Cozystack has to be installed with KubeVirt, as it
  is by default. Each worker takes 2 vCPUs, 2 GiB of memory and up to 20 GiB of
  disk unless you change that. Workers download containerd, the kubelet and
  flannel from GitHub and dl.k8s.io, so they need access to the Internet.

### Get cozypkg and flux

You need `cozypkg`, the package tool of Cozystack, and the `flux` command line
tool, which `cozypkg` runs to download the catalog. Take `cozypkg` from the
latest Cozystack release even if your platform is older. The commands put both
programs into `~/.local/bin`.

On Linux (for an ARM machine, set `ARCH=arm64`):

```bash
ARCH=amd64
mkdir -p ~/.local/bin && cd "$(mktemp -d)"
curl -fsSLO https://github.com/cozystack/cozystack/releases/download/v1.8.1/cozypkg-linux-$ARCH.tar.gz
curl -fsSLO https://github.com/cozystack/cozystack/releases/download/v1.8.1/cozypkg-checksums.txt
sha256sum --check --ignore-missing cozypkg-checksums.txt
tar -xzf cozypkg-linux-$ARCH.tar.gz -C ~/.local/bin cozypkg
curl -fsSLO https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_linux_$ARCH.tar.gz
curl -fsSLO https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_checksums.txt
sha256sum --check --ignore-missing flux_2.10.2_checksums.txt
tar -xzf flux_2.10.2_linux_$ARCH.tar.gz -C ~/.local/bin flux
cd - && export PATH="$HOME/.local/bin:$PATH"
```

On macOS (for an Intel Mac, set `ARCH=amd64`):

```bash
ARCH=arm64
mkdir -p ~/.local/bin && cd "$(mktemp -d)"
curl -fsSLO https://github.com/cozystack/cozystack/releases/download/v1.8.1/cozypkg-darwin-$ARCH.tar.gz
curl -fsSLO https://github.com/cozystack/cozystack/releases/download/v1.8.1/cozypkg-checksums.txt
shasum -a 256 --check --ignore-missing cozypkg-checksums.txt
tar -xzf cozypkg-darwin-$ARCH.tar.gz -C ~/.local/bin cozypkg
curl -fsSLO https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_darwin_$ARCH.tar.gz
curl -fsSLO https://github.com/fluxcd/flux2/releases/download/v2.10.2/flux_2.10.2_checksums.txt
shasum -a 256 --check --ignore-missing flux_2.10.2_checksums.txt
tar -xzf flux_2.10.2_darwin_$ARCH.tar.gz -C ~/.local/bin flux
cd - && export PATH="$HOME/.local/bin:$PATH"
```

Each check has to print `OK`. Then `cozypkg --version` prints
`cozypkg version v1.8.1`, and `flux --version` prints `flux version 2.10.2`.

### Connect the catalog (administrator)

Do this once for the whole platform, with the kubeconfig of its administrator:

```bash
cozypkg tap oci://ghcr.io/tym83/yanetes/catalog:v0.1.0
```

The platform now knows the catalog, but tenants do not see it yet. A `Package`
offers its applications to them:

```bash
kubectl apply -f - <<EOF
apiVersion: cozystack.io/v1alpha1
kind: Package
metadata:
  name: yanetes.apps
spec:
  variant: default
EOF
kubectl wait package/yanetes.apps --for=condition=Ready --timeout=5m
```

The API server of Cozystack then restarts to learn the new kinds, which takes up
to three minutes. Wait until it lists them and the restart is over:

```bash
until kubectl api-resources --api-group=apps.cozystack.io 2>/dev/null | grep yanetes; do sleep 5; done
kubectl -n cozy-system rollout status deployment/cozystack-api
```

**Do not press Enter through the questions of `cozypkg add`.** The output of
`tap` suggests `cozypkg add yanetes.apps`, which creates the same `Package`. In
v1.8.1 it can first ask for a variant of platform packages that the catalog does
not need, such as `cozystack.keycloak`, and Enter installs them. If you see such
a question, press Ctrl-C: nothing is created until the last one is answered.
Then use the manifest.

`tap` verifies a signature only when it is told whose it has to be, with the flags
`--certificate-identity` and `--certificate-oidc-issuer`. The catalog is signed by the workflow that
built it, and [cosign](https://docs.sigstore.dev/cosign/system_config/installation/)
verifies that before you connect it:

```bash
cosign verify ghcr.io/tym83/yanetes/catalog:v0.1.0 \
  --certificate-identity https://github.com/tym83/yanetes/.github/workflows/publish.yml@refs/heads/main \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

### Order the applications (tenant)

In the dashboard, open the marketplace of your tenant and choose Yanetes. The
same with manifests, for a tenant called `example`:

```bash
kubectl apply -f - <<EOF
apiVersion: apps.cozystack.io/v1alpha1
kind: Yanetes
metadata:
  name: demo
  namespace: tenant-example
spec:
  external: true
  workers:
    replicas: 0
---
apiVersion: apps.cozystack.io/v1alpha1
kind: YanetesHandbook
metadata:
  name: demo
  namespace: tenant-example
spec: {}
---
apiVersion: apps.cozystack.io/v1alpha1
kind: YanetesLab
metadata:
  name: demo
  namespace: tenant-example
spec: {}
EOF
kubectl -n tenant-example get yaneteses,yaneteshandbooks,yaneteslabs
```

`workers.replicas` is the number of machines. You can change it later. A change
from or to 0 replaces the pod of the control plane, other changes do not. After
you lower the number, delete the nodes that are gone from the ordered cluster,
the highest numbers first: `kubectl delete node yanetes-demo-worker-1`.

**Without `storageClass`, the objects of the cluster are lost when the pod of its
control plane is replaced**, for example when you change its values. Set
`storageClass` to a storage class of the platform before you create a cluster
whose content matters.

### Use the cluster

The kubeconfig is in the Secret `yanetes-<name>-admin-kubeconfig`:

```bash
kubectl -n tenant-example get tenantsecret yanetes-demo-admin-kubeconfig \
  -o go-template='{{index .data "admin.svc" | base64decode}}' > yanetes.kubeconfig
```

The address in this file is valid inside Cozystack only. Because of
`external: true` the API also has an address outside. Put it into the file:

```bash
IP=$(kubectl -n tenant-example get service yanetes-demo -o jsonpath='{.status.loadBalancer.ingress[0].ip}')
kubectl --kubeconfig yanetes.kubeconfig config set-cluster yanetes \
  --server "https://$IP:6443" --tls-server-name yanetes-demo.tenant-example.svc
kubectl --kubeconfig yanetes.kubeconfig get namespaces
```

### Open the handbook and the lab

Give a site a name of its own, which has to point to the ingress of your tenant.
The administrator knows which names do:

```bash
kubectl -n tenant-example patch yaneteslabs demo --type merge -p '{"spec":{"host":"lab.example.org"}}'
```

The site is then at `https://lab.example.org`. Without a name, only an
administrator of the platform can look at a site, because the roles of a tenant
do not include port forwarding:

```bash
kubectl -n tenant-example port-forward service/yanetes-lab-demo 8080:80
```

The page is then at <http://localhost:8080/labs/>. The Service of the handbook is
`yanetes-handbook-demo`.

### Remove

Tenants delete their orders first:

```bash
kubectl -n tenant-example delete yaneteses demo
kubectl -n tenant-example delete yaneteshandbooks demo
kubectl -n tenant-example delete yaneteslabs demo
```

Then the administrator removes the package and disconnects the catalog.
`cozypkg del` asks for a confirmation:

```bash
cozypkg del yanetes.apps
cozypkg untap yanetes.apps
```

Deleting a Yanetes order deletes everything stored in that cluster, and its
machines. If you remove the package while there are orders, they keep running, but
nobody can see or delete them through `apps.cozystack.io` any more.

## On any Kubernetes

You need `kubectl`, [Helm](https://helm.sh/docs/intro/install/) 3.8 or later, and
a cluster of version 1.29 or later with an amd64 node. Cozystack and Flux are not
needed.

### Create a control plane

```bash
helm install demo oci://ghcr.io/tym83/yanetes/charts/yanetes --version 0.1.0 \
  --namespace yanetes --create-namespace
kubectl -n yanetes rollout status deployment/demo
kubectl -n yanetes port-forward service/demo 6443:6443
```

The control plane is ready about half a minute after its images are there. Leave
the last command running. In another terminal, take the kubeconfig out of its
Secret and point it at the forwarded port:

```bash
kubectl -n yanetes get secret demo-admin-kubeconfig \
  -o go-template='{{index .data "admin.svc" | base64decode}}' > yanetes.kubeconfig
kubectl --kubeconfig yanetes.kubeconfig config set-cluster yanetes --server https://localhost:6443
kubectl --kubeconfig yanetes.kubeconfig version
kubectl --kubeconfig yanetes.kubeconfig create deployment web --image=nginx --replicas=2
kubectl --kubeconfig yanetes.kubeconfig get pods
```

```text
NAME                  READY   STATUS    RESTARTS   AGE
web-65f6444fd-m4wpf   0/1     Pending   0          3s
web-65f6444fd-szdgr   0/1     Pending   0          3s
```

The server calls itself `v1.37.1+ya`. nanny has made the pods, and yplanner has
found no node for them.

To keep the objects when the pod is replaced, add
`--set storageClass=<a storage class of your cluster>`. To reach the API from
outside without port forwarding, add `--set external=true`, which creates a
Service of the type `LoadBalancer`.

### Add workers

Workers are virtual machines, which Kubernetes starts with
[KubeVirt](https://kubevirt.io). Skip its installation if
`kubectl get kubevirt --all-namespaces` shows one that is `Deployed`.

The nodes of your cluster need hardware virtualization: `/dev/kvm` has to exist
on them. On rented virtual machines this is called nested virtualization and is
often switched off. The network of your cluster has to give every pod an address
that the others can route to; the test of this chart runs with Calico.

```bash
kubectl apply --server-side -f https://github.com/kubevirt/kubevirt/releases/download/v1.10.0/kubevirt-operator.yaml
kubectl apply -f https://github.com/kubevirt/kubevirt/releases/download/v1.10.0/kubevirt-cr.yaml
kubectl -n kubevirt wait kubevirt/kubevirt --for=condition=Available --timeout=15m
```

Then order the machines. Without `storageClass`, the first change from 0 workers
replaces the pod of the control plane once, because it installs CoreDNS, and the
objects are lost:

```bash
helm upgrade demo oci://ghcr.io/tym83/yanetes/charts/yanetes --version 0.1.0 \
  --namespace yanetes --reuse-values --set workers.replicas=1
kubectl -n yanetes get virtualmachineinstances
```

A machine downloads its programs after it has started, and joins when it has
them. Forward the port again if the control plane was replaced, and look at the
nodes:

```bash
kubectl --kubeconfig yanetes.kubeconfig get nodes
```

After you lower the number, delete the nodes that are gone, the highest numbers
first, for example with `kubectl --kubeconfig yanetes.kubeconfig delete node demo-worker-1`.
A worker keeps nothing: restarted from outside, it comes back empty and installs
itself again.

### Install the handbook and the lab

```bash
helm install handbook oci://ghcr.io/tym83/yanetes/charts/yanetes-handbook --version 0.1.0 \
  --namespace yanetes --create-namespace --wait
helm install lab oci://ghcr.io/tym83/yanetes/charts/yanetes-lab --version 0.1.0 \
  --namespace yanetes --wait
kubectl -n yanetes port-forward service/lab 8080:80
```

Open <http://localhost:8080/labs/>. The handbook is at `service/handbook`, under
`/handbook/`. With `--set host=lab.example.org` the chart creates an Ingress over
HTTPS, whose certificate comes from cert-manager.

### Remove

```bash
helm uninstall demo handbook lab --namespace yanetes
kubectl delete namespace yanetes
```

This deletes the machines and everything stored in that cluster.

## On your own computer

[kind](https://kind.sigs.k8s.io/) runs a cluster in Docker. On an amd64 computer
with 4 GB of memory for Docker, this is enough for a control plane without
workers, the handbook and the lab:

```bash
kind create cluster --name yanetes
```

Then follow [Create a control plane](#create-a-control-plane) and
[Install the handbook and the lab](#install-the-handbook-and-the-lab). On a
computer with an ARM processor, such as a Mac with an M chip, only the handbook
and the lab start. `kind delete cluster --name yanetes` removes everything.

### Install ya

`ya` is the client for the [namespace services](docs/SERVICES.md). They run on a
worker and are installed with `superapp=true`. `ya` passes every command it does
not know to `kubectl`. Set `OS` to `linux` or `darwin` and `ARCH` to `amd64` or
`arm64`:

```bash
OS=linux ARCH=amd64
cd "$(mktemp -d)"
curl -fsSLO https://github.com/tym83/yanetes/releases/download/v0.1.0/ya-v0.1.0-$OS-$ARCH.tar.gz
curl -fsSLO https://github.com/tym83/yanetes/releases/download/v0.1.0/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS   # on macOS: shasum -a 256 --check --ignore-missing
mkdir -p ~/.local/bin && tar -xzf ya-v0.1.0-$OS-$ARCH.tar.gz -C ~/.local/bin ya
cd - && export PATH="$HOME/.local/bin:$PATH"
```

The check has to print `OK`. The services listen inside the ordered cluster, so
forward their port first, and leave this command running:

```bash
kubectl --kubeconfig yanetes.kubeconfig -n yanetes-system port-forward deployment/superapp 7443:7443
```

In another terminal, connect a namespace and look at it:

```bash
kubectl --kubeconfig yanetes.kubeconfig create namespace shop
ya --kubeconfig yanetes.kubeconfig --superapp https://localhost:7443 -n shop enable --features=search
ya --kubeconfig yanetes.kubeconfig --superapp https://localhost:7443 -n shop status
```

## Troubleshooting

| What you see | What to do |
| --- | --- |
| Pods in the ordered cluster stay `Pending`, and `kubectl get nodes` finds none | The cluster has no workers. Set `workers.replicas` to 1 or more |
| The pod of the control plane stays `Pending` | `kubectl describe pod` names the reason. The pod needs an amd64 node and 880 MiB of memory; in a tenant, look at the quota as well |
| `superapp runs on a worker: set workers.replicas to 1 or more` | The services were switched on for a cluster without workers |
| `x509: certificate is valid for ..., not ...` | The kubeconfig has an address that the certificate does not name. Keep `--tls-server-name <service>.<namespace>.svc`, or set `host` to that address |
| The container `ydb` is restarted with `OOMKilled` | Raise `memory.ydb` |
| `no matches for kind "VirtualMachine"` | Workers need KubeVirt, and this cluster has none |
| A machine runs, but no node appears | It still installs itself or cannot reach the Internet. Its console shows the service `yanetes-node-setup`: `kubectl -n <namespace> logs -l vm.kubevirt.io/name=demo-worker-0 -c guest-console-log` |
| `ya` or a webhook in the ordered cluster times out | The API server does not reach pods there. The pod behind the webhook needs `hostNetwork: true` |
| `error: secrets is forbidden` in a tenant | Read `tenantsecret` in place of `secret` |

Questions and bugs: <https://github.com/tym83/yanetes/issues>.
