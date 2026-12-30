# Яnetes

A Kubernetes cluster whose API server, controllers and scheduler are written from scratch. You get its API and a kubeconfig. The API server, yapi, keeps the objects in YDB; nanny holds the controllers, and yplanner is the scheduler. All of them, with a YDB of one node, run in one pod.

**With the default values no pod can run in the ordered cluster.** It has no nodes, so whatever you create waits as `Pending`. Set `workers.replicas` to get nodes; they are virtual machines and need KubeVirt.

This is a research prototype. There is one instance of everything, and failover has never been tested.

## Parameters

### Workers

| Name | Description | Default |
|---|---|---|
| `workers.replicas` | Number of virtual machines, 0 to 10 | `0` |
| `workers.cores` | vCPUs of each machine | `2` |
| `workers.cpuLimit` | CPU limit of each machine. Empty: as much as it has vCPUs | `""` |
| `workers.memory` | Memory of each machine | `2Gi` |
| `workers.memoryRequest` | Memory the host sets aside for a machine. Empty: all of it | `""` |
| `workers.diskSize` | Disk of each machine for images and containers | `20Gi` |
| `superapp` | Install the [namespace services](../../../../../../docs/SERVICES.md). They run on a worker, so they need at least one | `false` |

### Access

| Name | Description | Default |
|---|---|---|
| `external` | Give the API an address outside of the cluster, through a LoadBalancer Service | `false` |
| `host` | Address or host name for the kubeconfig, once the external address is known. It is added to the certificate | `""` |
| `sshKeys` | Public SSH keys for the user `ubuntu` on the workers | `[]` |

### Storage and memory

| Name | Description | Default |
|---|---|---|
| `storageClass` | Storage class of the volume with the objects of the cluster. Empty: no volume | `""` |
| `storageSize` | Size of that volume | `5Gi` |
| `memory.ydb` | Memory limit of YDB | `1536Mi` |
| `memory.yapi` | Memory limit of the API server | `1Gi` |

## What it takes

The pod of the control plane requests 230m of CPU and 880 MiB of memory. An empty cluster uses about 450 MiB: 300 for YDB, 120 for yapi, and the rest for nanny and yplanner. With 3,000 ConfigMaps of 4 kB and 1,000 pods it used 810 MiB, of which YDB had 540. Its limits add up to 2.75 CPUs and 3 GiB. The images are built for amd64 only, because userver's own build image exists for nothing else, so the pod waits for an amd64 node.

## What lasts

Without `storageClass` the objects of the cluster last as long as the pod of its control plane: they survive a crash of any container, and are lost when the pod is replaced, for example by an upgrade or by a change of these values. With `storageClass` they are on a volume. The certificates and tokens are in Secrets of their own and stay the same in both cases.

A worker keeps nothing. When its machine is restarted from outside, it comes back empty under the same name and installs itself again.

## Access

The kubeconfig of the administrator is in the Secret `<release>-admin-kubeconfig`. Its key `admin.svc` has the address inside the surrounding cluster, and `admin.conf` has the one from `host`. The administrator is the only user made for people; yapi knows clients by bearer tokens and has no client certificates.

A NetworkPolicy admits other pods to the port of the API only. YDB asks nobody for a password, and is bound to the loopback address of the pod.

## What does not work

- There are no HorizontalPodAutoscalers, no binding of PersistentVolumes, and no signing of certificates, because nanny has no controllers for them.
- `kubectl apply --server-side` merges objects without field ownership, and there are no `managedFields`.
- yplanner ignores `topologySpreadConstraints`. Pod anti-affinity works.
- The control plane is outside of the pod network of the ordered cluster. It reaches the machines, and so `kubectl logs`, `exec` and `port-forward` work, but not the pods. An admission webhook or an aggregated API works only from a pod with `hostNetwork: true`, and `kubectl proxy` does not reach pods and Services.
- A worker holds a token of its own, but there is no Node authorizer: that token may read every Secret of the ordered cluster.
