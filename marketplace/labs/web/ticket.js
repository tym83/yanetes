import { $, element, start } from "./lab.js";

let created;

start("ticket", {
  manifest: `apiVersion: v1
kind: Service
metadata:
  name: storefront
  annotations:
    superapp.yanetes.io/paid-links: "true"
spec:
  selector: {app: storefront}
  ports:
    - port: 80
`,
  buttons: {
    "#approve": { request: () => ({ op: "approve", user: $("#user").value, value: $("#ticket").value.trim() }), done: "The ticket is approved." },
  },
  reset: () => { created = undefined; },
  asked: (request) => {
    if (request.op !== "apply") return;
    created = { by: request.user, name: /^\s*name:\s*(\S+)/m.exec(request.manifest)?.[1] };
  },
  show: () => [element("p", {}, created ? `The Service ${created.name} exists. ${created.by} created it.` : "There are no Services.")],
  check: () => {
    if (!created) return "The Service storefront does not exist yet.";
    if (created.name !== "storefront") return `The Service is called ${created.name}, not storefront.`;
    return created.by === "masha" ? "" : "anna created it. The task was to create it as masha.";
  },
});
