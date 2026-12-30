{{- /* The user data of a worker. Takes root, name, server, ca, token, proxyToken. */}}
{{- define "yanetes.cloudinit" -}}
#cloud-config
hostname: {{ .name }}
{{- with .root.Values.sshKeys }}
ssh_authorized_keys: {{ toJson . }}
{{- end }}
write_files:
  - path: /etc/modules-load.d/yanetes.conf
    content: "overlay\nbr_netfilter\nvxlan\n"
  - path: /etc/sysctl.d/90-yanetes.conf
    content: |
      net.ipv4.ip_forward = 1
      net.bridge.bridge-nf-call-iptables = 1
      net.bridge.bridge-nf-call-ip6tables = 1
  - path: /etc/yanetes/kubelet.conf
    permissions: "0600"
    encoding: b64
    content: {{ include "yanetes.kubeconfig" (dict "server" .server "ca" .ca "user" "node" "token" .token) | b64enc }}
  - path: /etc/yanetes/kube-proxy.conf
    permissions: "0600"
    encoding: b64
    content: {{ include "yanetes.kubeconfig" (dict "server" .server "ca" .ca "user" "kube-proxy" "token" .proxyToken) | b64enc }}
  - path: /etc/yanetes/kubelet.yaml
    encoding: b64
    content: {{ .root.Files.Get "files/kubelet.yaml" | b64enc }}
  - path: /etc/yanetes/kube-proxy.yaml
    content: |
      apiVersion: kubeproxy.config.k8s.io/v1alpha1
      kind: KubeProxyConfiguration
      clientConnection: {kubeconfig: /etc/yanetes/kube-proxy.conf, contentType: application/json}
      clusterCIDR: 10.113.0.0/16
      mode: iptables
      hostnameOverride: {{ .name }}
  - path: /etc/kube-flannel/net-conf.json
    content: |
      {"Network": "10.113.0.0/16", "EnableNFTables": false, "Backend": {"Type": "vxlan"}}
  - path: /etc/cni/net.d/10-flannel.conflist
    content: |
      {"name": "cbr0", "cniVersion": "0.3.1", "plugins": [
        {"type": "flannel", "delegate": {"hairpinMode": true, "isDefaultGateway": true}},
        {"type": "portmap", "capabilities": {"portMappings": true}}]}
  - path: /etc/systemd/system/containerd.service
    content: |
      [Unit]
      After=network.target
      [Service]
      ExecStart=/usr/local/bin/containerd
      Type=notify
      Delegate=yes
      KillMode=process
      Restart=always
      RestartSec=5
      LimitNOFILE=infinity
      TasksMax=infinity
      OOMScoreAdjust=-999
      [Install]
      WantedBy=multi-user.target
  {{- range $unit, $command := dict "kubelet" (printf "kubelet --kubeconfig=/etc/yanetes/kubelet.conf --config=/var/lib/kubelet/config.yaml --hostname-override=%s" .name) "kube-proxy" "kube-proxy --config=/etc/yanetes/kube-proxy.yaml" "flanneld" "flanneld --kube-subnet-mgr --kubeconfig-file=/etc/yanetes/kube-proxy.conf --ip-masq" }}
  - path: /etc/systemd/system/{{ $unit }}.service
    content: |
      [Unit]
      After=network-online.target containerd.service
      [Service]
      Environment=NODE_NAME={{ $.name }}
      ExecStart=/usr/local/bin/{{ $command }}
      Restart=always
      RestartSec=5
      [Install]
      WantedBy=multi-user.target
  {{- end }}
  - path: /usr/local/sbin/yanetes-node-setup
    permissions: "0755"
    encoding: b64
    content: {{ .root.Files.Get "files/node-setup.sh" | b64enc }}
  - path: /etc/systemd/system/yanetes-node-setup.service
    content: |
      [Unit]
      Description=Make this machine a worker of its Яnetes cluster
      Wants=network-online.target
      After=network-online.target
      StartLimitIntervalSec=0
      [Service]
      Type=oneshot
      RemainAfterExit=yes
      ExecStart=/usr/local/sbin/yanetes-node-setup
      Restart=on-failure
      RestartSec=15
      StandardOutput=journal+console
      StandardError=journal+console
      [Install]
      WantedBy=multi-user.target
runcmd:
  - [systemctl, enable, --now, --no-block, yanetes-node-setup.service]
{{- end }}
