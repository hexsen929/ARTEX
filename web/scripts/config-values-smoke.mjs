// Static production UI with synthetic API fixtures; no live database or service.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { mkdir, readFile, stat, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { extname, resolve } from "node:path";

const require = createRequire(process.env.OPENAI_UI_PLAYWRIGHT ?? import.meta.url);
const { chromium } = require("playwright");
const root = resolve("out"), artifacts = resolve("ui-artifacts");
await mkdir(artifacts, { recursive: true });
const server = createServer(async (req, res) => {
  try {
    let path = resolve(root, "." + decodeURIComponent(new URL(req.url, "http://localhost").pathname));
    if (!path.startsWith(root + "/")) throw Error("outside export");
    if ((await stat(path)).isDirectory()) path += "/index.html";
    const mime = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".woff2": "font/woff2", ".svg": "image/svg+xml" };
    res.writeHead(200, { "Content-Type": mime[extname(path)] ?? "application/octet-stream" });
    res.end(await readFile(path));
  } catch { res.writeHead(404).end(); }
});
await new Promise((done) => server.listen(0, "127.0.0.1", done));
const origin = `http://127.0.0.1:${server.address().port}`;
const browser = await chromium.launch({ headless: true });
const context = await browser.newContext();
await context.addInitScript(() => {
  localStorage.setItem("openai_token", "synthetic-config-values");
  localStorage.setItem("openai.locale", "en");
  Object.defineProperty(navigator, "clipboard", { value: { writeText: async (value) => { window.__copiedValue = value; } } });
});
const mutations = [], reveals = [], errors = [], unexpected = [];
let servers = [{ id: 11, name: "Synthetic browser config", transport: "stdio", command: "npx", args: ["synthetic-mcp"], env: { NODE_EXTRA_CA_CERTS: "/synthetic/ca.pem", PLAYWRIGHT_MCP_EXECUTABLE_PATH: "/synthetic/chromium", JSHOOK_MAX_INSTANCES: "2", API_KEY: "__masked__" }, enabled: false, tools: [] }];
let settings = { global_proxy: "__masked__", global_proxy_set: true, web_search_proxy: "__masked__", web_search_proxy_set: true, web_search_enabled: true, web_search_backend: "ddgs" };
const tool = { key: "synthetic_http", description: "Synthetic HTTP configuration", system: false, kind: "http", enabled: true, agents: [], schema: { type: "object", properties: { q: { type: "string" } } }, exec: { method: "GET", url: "https://synthetic.invalid/{q}", headers: { Authorization: "__masked__" }, body: "__masked__", proxy: "__masked__" } };
await context.route("**/*", (route) => new URL(route.request().url()).origin === origin ? route.continue() : route.abort());
await context.route("**/api/**", async (route) => {
  const req = route.request(), url = new URL(req.url()), path = url.pathname.replace(/^\/api/, ""), method = req.method();
  const input = method === "GET" ? undefined : req.postDataJSON();
  if (method !== "GET") mutations.push({ method, path, input });
  let data = {}, status = 200;
  if (path === "/health") data = { ok: true, version: "synthetic" };
  else if (path === "/tasks") data = { tasks: [], active: "" };
  else if (path === "/companies") data = [];
  else if (path === "/agents") data = { agents: [] };
  else if (path === "/intercept/pending") data = { pending: [] };
  else if (path === "/settings/noise") data = { profile: "off", profiles: [] };
  else if (path === "/sidebar-status") data = { tasks: {}, resources: { status: "unavailable", history: [] } };
  else if (path === "/mcp" && method === "GET") data = { servers };
  else if (path === "/mcp" && method === "POST") { servers = servers.map((row) => row.id === input.id ? { ...row, ...input } : row); data = { id: input.id }; }
  else if (/^\/mcp\/\d+\/tools$/.test(path)) data = { tools: [] };
  else if (path.startsWith("/visibility/")) data = { agents: [] };
  else if (path === "/tools") data = { tools: [tool] };
  else if (path === "/tools/custom/synthetic_http" && method === "PUT") data = { ok: true };
  else if (path === "/settings") { if (method === "PUT") settings = { ...settings, ...input }; data = settings; }
  else if (path === "/secrets/reveal" && method === "POST") { reveals.push(input); data = { value: `synthetic-revealed-${input.resource}` }; }
  else if (path.startsWith("/update/")) data = {};
  else { unexpected.push({ method, path }); status = 404; data = { error: "unexpected synthetic request" }; }
  await route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) });
});
const page = await context.newPage();
page.setDefaultTimeout(15000);
page.on("pageerror", (error) => errors.push(error.message));
async function clickResponse(locator, path) {
  const waiting = page.waitForResponse((response) => response.url().split("?")[0] === origin + "/api" + path && response.request().method() !== "GET");
  await locator.click();
  assert.equal((await waiting).status(), 200);
}
async function noMarkerInInputs() {
  assert.equal(await page.locator("input,textarea").evaluateAll((nodes) => nodes.some((node) => node.value.includes("__masked__"))), false, "internal markers are not editable text");
}

let failure;
try {
  await page.setViewportSize({ width: 1280, height: 1000 });
  await page.goto(origin + "/system/mcp/");
  await page.getByText("Synthetic browser config", { exact: true }).click();
  await page.getByLabel("NODE_EXTRA_CA_CERTS", { exact: true }).waitFor();
  assert.equal(await page.getByLabel("NODE_EXTRA_CA_CERTS", { exact: true }).inputValue(), "/synthetic/ca.pem");
  assert.equal(await page.getByLabel("API_KEY", { exact: true }).inputValue(), "");
  assert.equal(reveals.length, 0, "opening the editor does not reveal credentials");
  await noMarkerInInputs();
  await page.screenshot({ path: resolve(artifacts, "config-values-mcp-1280.png"), animations: "disabled" });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({ path: resolve(artifacts, "config-values-mcp-390.png"), animations: "disabled" });
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1));
  await page.setViewportSize({ width: 1280, height: 1000 });
  await page.getByLabel("NODE_EXTRA_CA_CERTS", { exact: true }).fill("/synthetic/new-ca.pem");
  await clickResponse(page.getByRole("button", { name: "Save", exact: true }), "/mcp");
  assert.equal(mutations.at(-1).input.env.API_KEY, "__masked__");
  assert.equal(mutations.at(-1).input.env.NODE_EXTRA_CA_CERTS, "/synthetic/new-ca.pem");
  await clickResponse(page.getByRole("button", { name: "View API_KEY", exact: true }), "/secrets/reveal");
  await page.getByText("synthetic-revealed-mcp", { exact: true }).waitFor();
  await page.getByRole("button", { name: "Hide API_KEY", exact: true }).click();
  assert.equal(await page.getByText("synthetic-revealed-mcp", { exact: true }).count(), 0);
  await clickResponse(page.getByRole("button", { name: "Copy API_KEY", exact: true }), "/secrets/reveal");
  await page.getByText("Copied", { exact: true }).first().waitFor();
  assert.equal(await page.evaluate(() => window.__copiedValue), "synthetic-revealed-mcp");
  await clickResponse(page.getByRole("button", { name: "Save", exact: true }), "/mcp");
  assert.equal(mutations.at(-1).input.env.API_KEY, "__masked__", "viewing or copying never overwrites a saved credential");
  await page.getByRole("button", { name: "Clear saved value for API_KEY", exact: true }).click();
  await page.getByRole("button", { name: "Remove JSHOOK_MAX_INSTANCES", exact: true }).click();
  await page.getByLabel("Configuration name", { exact: true }).fill("NEW_VAR");
  await page.getByLabel("Configuration value", { exact: true }).fill(" leading = value ");
  await page.getByRole("dialog").getByRole("button", { name: "Add", exact: true }).click();
  await clickResponse(page.getByRole("button", { name: "Save", exact: true }), "/mcp");
  assert.equal(mutations.at(-1).input.env.API_KEY, "");
  assert.equal(mutations.at(-1).input.env.NEW_VAR, " leading = value ");
  assert.equal(Object.hasOwn(mutations.at(-1).input.env, "JSHOOK_MAX_INSTANCES"), false);
  await page.goto(origin + "/system/tools/?tab=custom");
  await page.getByRole("button", { name: /synthetic_http/ }).click();
  await page.getByLabel("Authorization", { exact: true }).waitFor();
  await noMarkerInInputs();
  await clickResponse(page.getByRole("button", { name: "Save", exact: true }), "/tools/custom/synthetic_http");
  const savedTool = mutations.at(-1).input.exec;
  assert.equal(savedTool.headers.Authorization, "__masked__");
  assert.equal(savedTool.body, "__masked__");
  assert.equal(savedTool.proxy, "__masked__");

  await page.goto(origin + "/system/settings/");
  await page.locator("#global-proxy").waitFor();
  await noMarkerInInputs();
  const beforeClear = mutations.length;
  await page.getByRole("button", { name: "Clear saved value for global-proxy", exact: true }).click();
  assert.equal(mutations.length, beforeClear, "clearing edits the form until Save is clicked");
  const proxyCard = page.locator('[data-slot="card"]').filter({ has: page.locator("#global-proxy") });
  await clickResponse(proxyCard.getByRole("button", { name: "Save", exact: true }), "/settings");
  assert.equal(mutations.at(-1).input.global_proxy, "");
  assert.deepEqual(errors, []);
  assert.deepEqual(unexpected, []);
} catch (error) { failure = error; }
finally {
  await writeFile(resolve(artifacts, "config-values-results.json"), JSON.stringify({ passed: !failure, error: failure?.stack, errors, unexpected, mutations, reveals }, null, 2) + "\n");
  await context.close(); await browser.close(); await new Promise((done) => server.close(done));
}
if (failure) throw failure;
console.log("Configuration paths, hidden stored values, reveal/hide/copy, preserve/clear and mobile forms passed");
