// Every lab is first answered wrongly and then solved as a learner would: a
// check has to refuse a wrong answer and accept a right one.
import { expect, test } from "@playwright/test";

const LABS = ["placement", "priority", "search", "interview", "ticket"];

test.beforeEach(async ({ page, baseURL }) => {
  page.on("pageerror", (e) => { throw e; });
  // Nothing may come from another host.
  await page.route((url) => url.origin !== new URL(baseURL).origin, (route) => { throw new Error(`the page asks ${route.request().url()}`); });
});

async function open(page, lab) {
  await page.goto(`/labs/${lab}.html`);
  await expect(page.locator("body")).toHaveAttribute("data-ready", "true");
}

async function press(page, name) {
  await page.getByRole("button", { name, exact: true }).click();
  await expect(page.locator("#check")).toBeEnabled();
}

async function check(page, verdict) {
  await press(page, "Check my work");
  await expect(page.locator("#verdict")).toHaveText(verdict);
}

async function apply(page, ...changes) {
  const editor = page.locator("#manifest");
  let text = await editor.inputValue();
  for (const [from, to] of changes) {
    expect(text).toContain(from);
    text = text.replaceAll(from, to);
  }
  await editor.fill(text);
  await press(page, "Apply");
}

const says = (page, text) => expect(page.locator("#says")).toContainText(text);

test("three replicas, three nodes", async ({ page }) => {
  await open(page, "placement");
  await check(page, /has 0 pods/);
  await apply(page);
  await expect(page.locator("#cluster")).toContainText("0/3 nodes are available: 1 Insufficient cpu, 1 node(s) didn't match pod anti-affinity rules, 1 node(s) had untolerated taint {dedicated: index}.");
  await check(page, "2 of the 3 replicas still wait for a node.");
  await apply(page, ['cpu: "1"', "cpu: 100m"]);
  await check(page, /at least 500m/);
  await apply(page, ["cpu: 100m", "cpu: 500m"]);
  await check(page, "1 of the 3 replicas still wait for a node.");
  await apply(page, ["      containers:", "      tolerations:\n        - {key: dedicated, operator: Exists}\n      containers:"]);
  await check(page, "Done.");
  await page.goto("/labs/");
  await expect(page.locator("li", { hasText: "Three replicas" })).toContainText("Done.");
});

test("without the rule two replicas share a node", async ({ page }) => {
  await open(page, "placement");
  const text = await page.locator("#manifest").inputValue();
  await page.locator("#manifest").fill(text.replace(/ {6}affinity:[\s\S]*?(?= {6}containers:)/, "").replace('cpu: "1"', "cpu: 900m"));
  await press(page, "Apply");
  await check(page, /Two replicas share a node|still wait/);
});

test("the cost of priority", async ({ page }) => {
  await open(page, "priority");
  await check(page, "Apply the pod urgent first.");
  await apply(page);
  await expect(page.locator("#cluster")).toContainText("0/2 nodes are available: 2 Insufficient cpu.");
  await check(page, "urgent still waits for a node.");
  await apply(page, ["ordinary", "important"]);
  await check(page, /ledger had to go/);
  await press(page, "Reset");
  await apply(page, ['cpu: "4"', 'cpu: "1"']);
  await check(page, /at least 2 CPUs/);
  await apply(page, ['cpu: "1"', 'cpu: "3"']);
  await check(page, "Done.");
});

test("first in the results", async ({ page }) => {
  await open(page, "search");
  for (const filter of ["Minusinsk", "Baden-Baden", "AGS"]) await expect(page.locator("#cluster")).toContainText(filter);
  await check(page, "Still filtered: florist, bakery, museum.");
  await apply(page);
  await expect(page.locator("#cluster")).toContainText("Minusinsk");
  await says(page, "Minusinsk: Paid ownership links");
  await apply(page, ['  annotations:\n    superapp.yanetes.io/paid-links: "true"\n', ""]);
  await check(page, "Still filtered: florist, museum.");
  await apply(page, ["bakery", "florist"]);
  await apply(page, ["florist", "museum"]);
  await check(page, "Done.");
});

test("the hiring process", async ({ page }) => {
  await open(page, "interview");
  await check(page, "Apply the pod candidate first.");
  await apply(page);
  await check(page, /not been invited/);
  await press(page, "Wait 10 seconds");
  await expect(page.locator("#cluster")).toContainText("connection refused on port 80");
  await check(page, /was rejected/);
  // The clock alone does not help: the same candidate fails again.
  await press(page, "Wait 6 months");
  await press(page, "Wait 10 seconds");
  await check(page, /was rejected/);
  await apply(page, ["containerPort: 80", "containerPort: 8080"]);
  for (let i = 0; i < 4; i++) await press(page, "Wait 10 seconds");
  await check(page, "candidate is still at TeamMatching.");
  await page.locator("#team").fill("search");
  await press(page, "Take candidate into this team");
  await press(page, "Wait 10 seconds");
  await expect(page.locator("#cluster")).toContainText("Running, ready");
  await check(page, "Done.");
});

test("a ticket for every change", async ({ page }) => {
  await open(page, "ticket");
  await check(page, /does not exist yet/);
  await apply(page);
  await says(page, "Tracker: attach a ticket");
  await apply(page, ["  annotations:\n", "  annotations:\n    superapp.yanetes.io/ticket: SHOP-7\n"]);
  await says(page, "ticket SHOP-7 is waiting for approval from anna");
  await page.locator("#ticket").fill("SHOP-7");
  await press(page, "Approve");
  await says(page, "Only the service owner");
  await page.locator("#user").selectOption("anna");
  await press(page, "Approve");
  await says(page, "The ticket is approved.");
  await apply(page);
  await says(page, "paid service links");
  await apply(page, ['    superapp.yanetes.io/paid-links: "true"\n', ""]);
  await check(page, /as masha/);
  await page.locator("#user").selectOption("masha");
  await apply(page);
  await check(page, "Done.");
});

test("what cannot be read is refused", async ({ page }) => {
  await open(page, "placement");
  await page.locator("#manifest").fill("kind: [");
  await press(page, "Apply");
  await says(page, "Refused:");
  await press(page, "Reset");
  await expect(page.locator("#manifest")).toHaveValue(/kind: Deployment/);
});

for (const lab of ["", ...LABS.map((l) => `${l}.html`)]) {
  test(`the page /labs/${lab} fits its width`, async ({ page }) => {
    await page.goto(`/labs/${lab}`);
    if (lab) {
      await expect(page.locator("body")).toHaveAttribute("data-ready", "true");
      await press(page, "Apply");
    }
    const wide = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(wide).toBeLessThanOrEqual(0);
  });
}
