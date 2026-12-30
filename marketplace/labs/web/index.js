import { element, isPassed } from "./lab.js";

for (const a of document.querySelectorAll("[data-lab]")) {
  if (isPassed(a.dataset.lab)) a.closest("li").append(" ", element("span", { class: "good" }, "Done."));
}
