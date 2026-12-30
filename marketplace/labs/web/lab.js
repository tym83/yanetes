// What the lab pages share: the engine, tables, and the check.
export const $ = (selector) => document.querySelector(selector);

// element("td", { class: "n" }, 5) makes an element; text is never read as HTML.
export function element(tag, attributes = {}, ...children) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attributes)) {
    if (v !== false && v !== undefined) e.setAttribute(k, v === true ? "" : v);
  }
  e.append(...children);
  return e;
}

// table takes numbers as { n: text }, to align them.
export function table(head, rows) {
  const cell = (tag, attributes) => (c) => (c?.n !== undefined ? element(tag, { class: "n", ...attributes }, c.n) : element(tag, attributes, c));
  return element("div", { class: "wide" }, element("table", {},
    element("thead", {}, element("tr", {}, ...head.map(cell("th", { scope: "col" })))),
    element("tbody", {}, ...rows.map((r) => element("tr", {}, ...r.map(cell("td", {})))))));
}

async function load() {
  await import("./wasm_exec.js");
  const go = new globalThis.Go();
  const ready = new Promise((resolve) => globalThis.addEventListener("yanetes-lab-ready", resolve, { once: true }));
  const response = await fetch("lab.wasm");
  if (!response.ok) throw new Error(`lab.wasm: ${response.status}`);
  const { instance } = await WebAssembly.instantiate(await response.arrayBuffer(), go.importObject);
  go.run(instance);
  await ready;
  return async (request) => JSON.parse(await globalThis.yanetesLab(JSON.stringify(request)));
}

const passed = () => new Set(JSON.parse(localStorage.getItem("yanetes-labs") ?? "[]"));
export const isPassed = (lab) => passed().has(lab);

// What the nodes and pods tables show. A lab may name columns of its own.
export function cluster(state, columns = [["Priority", (p) => ({ n: p.priority })], ["CPU", (p) => ({ n: p.cpu })]]) {
  const out = [element("h3", {}, "Nodes"), table(["Node", { n: "CPU" }, { n: "Requested" }, "Taints"], state.nodes.map((n) => [n.name, { n: n.cpu }, { n: n.used }, n.taints || "none"])), element("h3", {}, "Pods")];
  if (!state.pods.length) return [...out, element("p", {}, "There are no pods.")];
  out.push(table(["Pod", "Node", "Status", ...columns.map(([name, of]) => (of(state.pods[0])?.n !== undefined ? { n: name } : name))],
    state.pods.map((p) => [p.name, p.node || "none", p.ready ? `${p.phase}, ready` : p.phase, ...columns.map(([, of]) => of(p))])));
  for (const message of new Set(state.pods.map((p) => p.message).filter(Boolean))) {
    out.push(element("p", { class: "bad" }, `${state.pods.filter((p) => p.message === message).map((p) => p.name).join(", ")}: ${message}`));
  }
  return out;
}

// start opens a lab. page.manifest is what the editor starts with, page.show
// draws the state, page.check says what is still missing, or nothing when the
// lab is done. page.buttons connects further buttons to requests.
export async function start(lab, page) {
  const verdict = $("#verdict");
  const says = $("#says");
  const controls = document.querySelectorAll("[data-wait]");
  try {
    const engine = await load();
    let state;
    const ask = async (request, done) => {
      for (const c of controls) c.disabled = true;
      try {
        state = await engine(request);
        says.className = state.warnings ? "" : "good";
        says.textContent = [done, ...(state.warnings ?? [])].filter(Boolean).join(" ");
        page.asked?.(request, state);
        $("#cluster").replaceChildren(...page.show(state));
      } catch (e) {
        says.className = "bad";
        says.textContent = `Refused: ${e.message}`;
        page.refused?.(e.message);
      } finally {
        for (const c of controls) c.disabled = false;
      }
    };
    const editor = $("#manifest");
    const reset = () => {
      editor.value = page.manifest;
      verdict.textContent = "";
      page.reset?.();
      return ask({ op: "open", lab }, "");
    };
    $("#apply").addEventListener("click", () => ask({ op: "apply", manifest: editor.value, user: $("#user")?.value }, "Applied."));
    $("#reset").addEventListener("click", reset);
    for (const [id, button] of Object.entries(page.buttons ?? {})) $(id).addEventListener("click", () => ask(button.request(), button.done));
    $("#check").addEventListener("click", () => {
      const missing = page.check(state);
      verdict.className = missing ? "bad" : "good";
      verdict.textContent = missing || "Done.";
      if (!missing) localStorage.setItem("yanetes-labs", JSON.stringify([...passed().add(lab)]));
    });
    await reset();
    document.body.dataset.ready = "true";
  } catch (e) {
    verdict.className = "bad";
    verdict.textContent = `The lab did not start: ${e.message}`;
    throw e;
  }
}
