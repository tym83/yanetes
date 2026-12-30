import { element, start, table } from "./lab.js";

start("search", {
  manifest: `apiVersion: v1
kind: Pod
metadata:
  name: bakery
  annotations:
    superapp.yanetes.io/paid-links: "true"
spec:
  containers:
    - name: bakery
      image: example
`,
  show: ({ rows }) => [
    table(["Pod", { n: "Score" }, "Filters"], rows.map((r) => [r.name, { n: r.score.toFixed(2) }, (r.findings ?? []).map((f) => `${f.filter}: ${f.reason}`).join("; ") || "none"])),
    element("p", { class: "dim" }, "Signed: Platon Shchukin"),
  ],
  check: ({ rows }) => {
    const missing = ["bakery", "florist", "museum", "tailor"].filter((n) => !rows.some((r) => r.name === n));
    if (missing.length) return `${missing.join(" and ")} is gone. Reset, and replace it instead.`;
    const caught = rows.filter((r) => r.findings?.length).map((r) => r.name);
    return caught.length ? `Still filtered: ${caught.join(", ")}.` : "";
  },
});
