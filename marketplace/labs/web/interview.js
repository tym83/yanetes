import { $, cluster, element, start, table } from "./lab.js";

const day = (t) => t.slice(0, 19).replace("T", " ");

start("interview", {
  manifest: `apiVersion: v1
kind: Pod
metadata:
  name: candidate
spec:
  containers:
    - name: server
      image: example
      ports:
        - containerPort: 80
`,
  buttons: {
    "#ten": { request: () => ({ op: "wait", seconds: 10 }), done: "Ten seconds have passed." },
    "#half-year": { request: () => ({ op: "wait", seconds: 180 * 86400 }), done: "Six months have passed." },
    "#hire": { request: () => ({ op: "team", name: "candidate", value: $("#team").value.trim() }), done: "The team is written on the pod. The next section will read it." },
  },
  show: (state) => [
    element("p", {}, `The clock says ${day(state.now)} UTC.`),
    ...cluster(state, []),
    ...state.pods.filter((p) => p.interview).map((p) => table(["Pod", "Stage", { n: "Attempt" }, "Next step", "Reason"],
      [[p.name, p.interview.stage, { n: p.interview.attempt }, p.interview.stage === "Hired" ? `hired by ${p.interview.team}` : day(new Date(p.interview.next).toISOString()), p.interview.reason ?? ""]])),
  ],
  check: ({ pods }) => {
    const pod = pods.find((p) => p.name === "candidate");
    if (!pod) return "Apply the pod candidate first.";
    const i = pod.interview;
    if (!i) return "candidate has not been invited yet. Let some time pass.";
    if (i.stage === "Rejected") return `candidate was rejected: ${i.reason}.`;
    if (i.stage !== "Hired") return `candidate is still at ${i.stage}.`;
    if (i.team !== "search") return `candidate went to the team ${i.team}, not to search.`;
    return pod.ready ? "" : "candidate is hired, but not ready yet.";
  },
});
