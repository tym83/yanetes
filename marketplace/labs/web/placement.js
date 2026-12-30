import { cluster, start } from "./lab.js";

const milli = (cpu) => (cpu.endsWith("m") ? Number(cpu.slice(0, -1)) : Number(cpu) * 1000);

start("placement", {
  manifest: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: search
spec:
  replicas: 3
  selector:
    matchLabels: {app: search}
  template:
    metadata:
      labels: {app: search}
    spec:
      affinity:
        podAntiAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            - topologyKey: kubernetes.io/hostname
              labelSelector:
                matchLabels: {app: search}
      containers:
        - name: search
          image: example
          resources:
            requests: {cpu: "1"}
`,
  show: (state) => cluster(state, [["CPU", (p) => ({ n: p.cpu })]]),
  check: ({ pods }) => {
    const replicas = pods.filter((p) => p.name.startsWith("search-"));
    if (replicas.length !== 3) return `The Deployment search has ${replicas.length} pods, not 3.`;
    if (replicas.some((p) => milli(p.cpu) < 500)) return "Each replica has to request at least 500m of CPU.";
    const waiting = replicas.filter((p) => !p.node).length;
    if (waiting) return `${waiting} of the 3 replicas still wait for a node.`;
    if (new Set(replicas.map((p) => p.node)).size !== 3) return "Two replicas share a node.";
    return "";
  },
});
