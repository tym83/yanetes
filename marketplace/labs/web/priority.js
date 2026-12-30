import { cluster, start } from "./lab.js";

const milli = (cpu) => (cpu.endsWith("m") ? Number(cpu.slice(0, -1)) : Number(cpu) * 1000);

start("priority", {
  manifest: `apiVersion: v1
kind: Pod
metadata:
  name: urgent
spec:
  priorityClassName: ordinary
  containers:
    - name: urgent
      image: example
      resources:
        requests: {cpu: "4"}
`,
  show: (state) => cluster(state),
  check: ({ pods }) => {
    const names = pods.map((p) => p.name);
    const lost = ["shop", "ledger"].filter((n) => !names.includes(n));
    if (lost.length) return `${lost.join(" and ")} had to go. Reset, and ask for less.`;
    const urgent = pods.find((p) => p.name === "urgent");
    if (!urgent) return "Apply the pod urgent first.";
    if (!urgent.node) return "urgent still waits for a node.";
    if (milli(urgent.cpu) < 2000) return "urgent has to request at least 2 CPUs.";
    if (names.includes("report")) return "report still runs.";
    return "";
  },
});
