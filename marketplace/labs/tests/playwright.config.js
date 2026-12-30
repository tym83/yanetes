import { defineConfig, devices } from "@playwright/test";

// SITE is the directory that marketplace/labs/build.sh made, or the address of
// a running lab. CHROME is a browser to use in place of Playwright's own.
const site = process.env.SITE ?? "../../../_site";
const remote = site.startsWith("http");

export default defineConfig({
  testDir: ".",
  timeout: 60_000,
  expect: { timeout: 20_000 },
  workers: 1,
  forbidOnly: Boolean(process.env.CI),
  reporter: "list",
  use: { baseURL: remote ? site : "http://127.0.0.1:8941", locale: "en-GB", launchOptions: { executablePath: process.env.CHROME || undefined } },
  webServer: remote ? undefined : { command: `node serve.js ${site} 8941`, port: 8941 },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"] } },
    { name: "phone", use: { ...devices["Pixel 7"] } },
  ],
});
