#!/usr/bin/env bash
# Install the extension beside the existing control plane, without restarting it.
set -euo pipefail
NS=${NS:-tenant-yanetes}
NODE=${1:-yx-1}
K=(kubectl --kubeconfig "${KUBECONFIG_WORKSHOP:-$HOME/workshop.txt}" --context "${KUBE_CONTEXT:-admin@workshop}" -n "$NS")
vm() { KUBECONFIG="${KUBECONFIG_WORKSHOP:-$HOME/workshop.txt}" virtctl --context "${KUBE_CONTEXT:-admin@workshop}" -n "$NS" ssh "ubuntu@vmi/vm-instance-$NODE" --local-ssh-opts='-o StrictHostKeyChecking=no' --local-ssh-opts='-o UserKnownHostsFile=/dev/null' --local-ssh-opts='-o LogLevel=ERROR' -c "$1"; }
IP=$("${K[@]}" get vmi "vm-instance-$NODE" -o jsonpath='{.status.interfaces[0].ipAddress}')
BUILDER=$("${K[@]}" get pod builder -o jsonpath='{.status.podIP}')
"${K[@]}" exec builder -c cxx -- sh -ec "
  mkdir -p /work/superapp/pki /work/out/www/superapp
  cd /work/superapp/pki
  openssl req -newkey rsa:2048 -nodes -keyout tls.key -subj /CN=superapp.yanetes-system.svc -out tls.csr 2>/dev/null
  printf '[ext]\nsubjectAltName=DNS:superapp.yanetes-system.svc,DNS:superapp.yanetes-system.svc.cluster.local,IP:$IP,IP:127.0.0.1\n' > san.cnf
  openssl x509 -req -in tls.csr -CA /work/run/pki/ca.crt -CAkey /work/run/pki/ca.key -CAcreateserial -days 365 -extfile san.cnf -extensions ext -out tls.crt 2>/dev/null
  cp /work/run/pki/ca.crt .
  cp /work/bin/superapp /work/bin/yplanner /work/out/www/superapp/
  cp /work/src/hack/superapp/tank.py /work/out/www/superapp/
"
"${K[@]}" exec builder -c go -- env PATH=/work/bin:/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin /work/bin/ya --kubeconfig /work/run/admin.conf --context ya install --endpoint-ip "$IP" --ca-file /work/run/pki/ca.crt
# Use a service-account identity for controller-owned annotations. Keep its
# kubeconfig private, outside the unauthenticated binary download directory.
"${K[@]}" exec builder -c go -- sh -ec '
  umask 077
  /work/bin/kubectl --kubeconfig /work/run/admin.conf --context ya -n yanetes-system create token superapp --duration=24h > /work/superapp/token
  python3 - <<"PY"
import base64, json, pathlib, subprocess
root=pathlib.Path("/work/superapp")
source=json.loads(subprocess.check_output(["/work/bin/kubectl","--kubeconfig","/work/run/admin.conf","--context","ya","config","view","--minify","-o","json"]))
config={"apiVersion":"v1","kind":"Config","clusters":[{"name":"ya","cluster":{"server":source["clusters"][0]["cluster"]["server"],"certificate-authority-data":base64.b64encode((root/"pki/ca.crt").read_bytes()).decode()}}],"users":[{"name":"superapp","user":{"tokenFile":"/home/ubuntu/yanetes-superapp/token"}}],"contexts":[{"name":"ya","context":{"cluster":"ya","user":"superapp"}}],"current-context":"ya"}
(root/"controller.conf").write_text(json.dumps(config))
PY
'
"${K[@]}" exec builder -c cxx -- tar -C /work/superapp -czf - pki/ca.crt pki/tls.crt pki/tls.key controller.conf token |
  KUBECONFIG="${KUBECONFIG_WORKSHOP:-$HOME/workshop.txt}" virtctl --context "${KUBE_CONTEXT:-admin@workshop}" -n "$NS" ssh "ubuntu@vmi/vm-instance-$NODE" --local-ssh-opts='-o StrictHostKeyChecking=no' --local-ssh-opts='-o UserKnownHostsFile=/dev/null' --local-ssh-opts='-o LogLevel=ERROR' -c 'umask 077; mkdir -p /home/ubuntu/yanetes-superapp; tar -xzf - -C /home/ubuntu/yanetes-superapp'
vm "set -e
  release=/home/ubuntu/yanetes-superapp/releases/\$(date -u +%Y%m%d%H%M%S)
  mkdir -p \"\$release\"
  for file in superapp yplanner tank.py; do curl -fsS http://$BUILDER:8099/superapp/\$file -o \"\$release/\$file\"; chmod +x \"\$release/\$file\"; done
  ln -sfn \"\$release\" /home/ubuntu/yanetes-superapp/current
  sudo install -d -o ubuntu -g ubuntu /var/lib/yanetes-superapp/tank
  sudo tee /etc/systemd/system/yanetes-superapp.service >/dev/null <<'UNIT'
[Unit]
After=network-online.target
[Service]
User=ubuntu
Environment=PATH=/home/ubuntu/yanetes-tank-venv/bin:/usr/local/bin:/usr/bin:/bin
ExecStart=/home/ubuntu/yanetes-superapp/current/superapp --kubeconfig=/home/ubuntu/yanetes-superapp/controller.conf --tls-cert=/home/ubuntu/yanetes-superapp/pki/tls.crt --tls-key=/home/ubuntu/yanetes-superapp/pki/tls.key --tank-runner=/home/ubuntu/yanetes-superapp/current/tank.py --refresh-token-file=/home/ubuntu/yanetes-superapp/token
Restart=on-failure
[Install]
WantedBy=multi-user.target
UNIT
  sudo tee /etc/systemd/system/yanetes-ranking.service >/dev/null <<'UNIT'
[Unit]
After=network-online.target yanetes-superapp.service
[Service]
User=ubuntu
ExecStart=/home/ubuntu/yanetes-superapp/current/yplanner --kubeconfig=/home/ubuntu/yanetes-superapp/controller.conf --scheduler-name=yanetes-1922 --ranking-1922 --qps=40
Restart=on-failure
[Install]
WantedBy=multi-user.target
UNIT
  sudo systemctl daemon-reload
  sudo systemctl enable yanetes-superapp yanetes-ranking
  sudo systemctl restart yanetes-superapp yanetes-ranking
  systemctl is-active yanetes-superapp yanetes-ranking
"
echo "superapp on https://$IP:7443; the service renews its own controller token"
