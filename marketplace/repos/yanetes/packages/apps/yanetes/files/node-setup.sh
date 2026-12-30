#!/usr/bin/env bash
# Turns a plain Ubuntu 24.04 machine into a worker: upstream containerd,
# kubelet, kube-proxy and flannel. Runs as a systemd service until it succeeds.
# What it downloads is what hack/workshop/node-cloud-init.yaml installs on the
# project's own stand; every file is checked against its SHA-256 sum.
set -euo pipefail
done=/var/lib/yanetes-node-ready
[ ! -e "$done" ] || exit 0

# Images and containers go to the data disk: the root disk is small.
disk=/dev/disk/by-id/virtio-yadata
blkid "$disk" >/dev/null || mkfs.ext4 -q "$disk"
mkdir -p /data
grep -q ' /data ' /etc/fstab || echo "$disk /data ext4 defaults,nofail 0 2" >>/etc/fstab
mountpoint -q /data || mount /data
for dir in /var/lib/containerd /var/lib/kubelet /var/log/pods /usr/local/bin; do
	mkdir -p "/data$dir" "$dir"
	grep -q " $dir " /etc/fstab || echo "/data$dir $dir none bind,nofail,x-systemd.requires-mounts-for=/data 0 0" >>/etc/fstab
	mountpoint -q "$dir" || mount "$dir"
done
cp /etc/yanetes/kubelet.yaml /var/lib/kubelet/config.yaml

modprobe -a overlay br_netfilter vxlan
sysctl -q --system
export DEBIAN_FRONTEND=noninteractive
apt-get -qq update
apt-get -qq install -y --no-install-recommends iptables conntrack socat ethtool curl >/dev/null

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fetch() { # url sha256 name
	curl -fsSL --retry 5 --retry-all-errors -o "$work/$3" "$1"
	echo "$2  $work/$3" | sha256sum --check --quiet
}
github=https://github.com
fetch $github/containerd/containerd/releases/download/v2.4.2/containerd-2.4.2-linux-amd64.tar.gz 35880c1dd4627e8ce56526bfabb39c144e83458ffdb197ce6f05d17d94d7d91e containerd.tgz
fetch $github/opencontainers/runc/releases/download/v1.5.2/runc.amd64 599f6f94ff8c5057241eff0d54c3c74f95c34935b6457b33fe545defc61e9488 runc
fetch $github/containernetworking/plugins/releases/download/v1.9.1/cni-plugins-linux-amd64-v1.9.1.tgz b98f74a0f8522f0a83867178729c1aa70f2158f90c45a2ca8fa791db1c76b303 cni.tgz
fetch $github/flannel-io/cni-plugin/releases/download/v1.9.1-flannel3/flannel-amd64 82bf5fcdbd8ee7b9a9337fef81dbca163550141971a9f76ca426dd97e74d38ed flannel
fetch $github/flannel-io/flannel/releases/download/v0.28.10/flanneld-amd64 124a6f820744296a538670c67da18d29f9d49ce34f916a3a52d6bbebd4e85c9c flanneld
fetch https://dl.k8s.io/v1.37.1/bin/linux/amd64/kubelet cee008c1640c3b41820ef31d35b3cffc132b0c4b78c288be2b8022ebc7aa8293 kubelet
fetch https://dl.k8s.io/v1.37.1/bin/linux/amd64/kube-proxy 3f1dc2394bfe627927c17e8226b1a94c842529217c06436ddfeb73de8407b6e0 kube-proxy

mkdir -p /opt/cni/bin /etc/containerd
tar -C /usr/local -xzf "$work/containerd.tgz"
tar -C /opt/cni/bin -xzf "$work/cni.tgz"
install -m 755 "$work/flannel" /opt/cni/bin/flannel
install -m 755 "$work/runc" /usr/local/sbin/runc
install -m 755 "$work/flanneld" "$work/kubelet" "$work/kube-proxy" /usr/local/bin/
/usr/local/bin/containerd config default | sed 's/SystemdCgroup = false/SystemdCgroup = true/' >/etc/containerd/config.toml
systemctl daemon-reload
systemctl enable --now containerd flanneld kube-proxy kubelet
touch "$done"
