// CI-only checks against the production static export and synthetic APIs.
// No OpenAI process, database, proxy engine, target or registered VPS is contacted.
import assert from "node:assert/strict";
import { mkdir, readFile, stat, writeFile } from "node:fs/promises";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { extname, resolve } from "node:path";

const require = createRequire(process.env.OPENAI_UI_PLAYWRIGHT ?? import.meta.url);
const { chromium } = require("playwright");
const root = resolve("out");
const artifacts = resolve("ui-artifacts");
await mkdir(artifacts, { recursive: true });
const mime = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".json": "application/json", ".svg": "image/svg+xml", ".png": "image/png", ".woff2": "font/woff2" };
const server = createServer(async (req, res) => {
  try {
    let path = resolve(root, "." + decodeURIComponent(new URL(req.url, "http://localhost").pathname));
    if (path !== root && !path.startsWith(root + "/")) throw new Error("outside static export");
    if ((await stat(path)).isDirectory()) path += "/index.html";
    res.writeHead(200, { "Content-Type": mime[extname(path)] ?? "application/octet-stream" });
    res.end(await readFile(path));
  } catch {
    res.writeHead(404).end();
  }
});
await new Promise((done) => server.listen(0, "127.0.0.1", done));
const origin = `http://127.0.0.1:${server.address().port}`;
const browser = await chromium.launch({ headless: true });
const context = await browser.newContext({ timezoneId: "Asia/Shanghai" });
await context.addInitScript(() => {
  localStorage.setItem("openai_token", "synthetic-proxy-restoration-fixture");
  localStorage.setItem("openai.locale", "en");
});
const externalRequests = [];
await context.route("**/*", (route) => {
  const url = new URL(route.request().url());
  if (url.origin === origin) return route.continue();
  externalRequests.push(url.origin);
  return route.abort();
});

const requests = [];
const mutations = [];
const unexpectedMutations = [];
const pageErrors = [];
const records = [];
const now = new Date().toISOString();
const nodeHTTP = { id: "legacy-http", name: "Synthetic carried HTTP exit", type: "http", server: "proxy-http.example", port: 18080, sticky_minutes: 0, credentials_set: true, disabled: false };
const nodeSOCKS = { id: "legacy-socks", name: "Synthetic disabled SOCKS exit", type: "socks5", server: "proxy-socks.example", port: 11080, sticky_minutes: 0, credentials_set: false, disabled: true };
let proxyConfig = { enabled: false, auto: false, mihomo_path: "", health_url: "https://health.example/synthetic", health_interval_seconds: 60, health_timeout_ms: 5000, rotate_seconds: 0, exhaustion: "fail_closed", pinned_id: "", legacy_imported: true, subscriptions: [], nodes: [] };
let proxyStatus = { requested_enabled: false, enabled: false, auto: false, backend: "native", state: "disabled", error: "", current_id: "", pinned_id: "", health: [] };
const poolResponse = () => ({ config: proxyConfig, status: proxyStatus });
const savedSOCKS = { id: 7, version: 3, kind: "socks5", label: "Synthetic saved SOCKS host", host: "saved-socks.example", port: 11080, user: "", note: "Synthetic registered exit", enabled: true, prefer_callback: false, prefer_egress: false, socks_user: "synthetic-socks-user", host_key_sha256: "", has_key: false, has_password: false, has_socks_password: true };
const savedSSH = { ...savedSOCKS, id: 8, version: 2, kind: "ssh", label: "Synthetic saved SSH host", host: "saved-ssh.example", port: 22, user: "synthetic-user", socks_user: "", has_key: true, has_socks_password: false };
const conflictMessage = "The record changed or no longer exists";
let conflictNextEgress = false;
let failNextPoolEnable = false;
let egressApplied = 0;

await context.route("**/api/**", async (route) => {
  const request = route.request();
  const url = new URL(request.url());
  const path = url.pathname.replace(/^\/api/, "");
  const method = request.method();
  const input = ["POST", "PATCH", "PUT"].includes(method) ? request.postDataJSON() : undefined;
  const entry = { method, path, input };
  requests.push(entry);
  if (method !== "GET") mutations.push(entry);
  let status = 200;
  let data = {};
  if (method === "GET" && path === "/health") data = { ok: true, version: "2.4.26-synthetic", isolation: { mode: "degraded", reason: "Synthetic UI fixture" } };
  else if (method === "GET" && path === "/companies") data = [];
  else if (method === "GET" && path === "/tasks") data = { tasks: [], active: "" };
  else if (method === "GET" && path === "/agents") data = { agents: [] };
  else if (method === "GET" && path === "/settings") data = {};
  else if (method === "GET" && path === "/sidebar-status") data = { tasks: { total: 0, running: 0, queued: 0, paused: 0, terminal: 0 }, resources: { status: "unavailable", interval_seconds: 5, window_seconds: 60, platform: "synthetic", history: [] } };
  else if (method === "GET" && path === "/proxy-pool") data = poolResponse();
  else if (method === "PUT" && /^\/proxy-pool\/nodes\/[^/]+$/.test(path)) {
    const id = decodeURIComponent(path.split("/").pop());
    if (Object.keys(input).length !== 1 || typeof input.disabled !== "boolean" || !proxyConfig.nodes.some((node) => node.id === id)) {
      status = 400; data = { error: "Synthetic node update requires an existing id and disabled boolean" };
    } else {
      proxyConfig = { ...proxyConfig, nodes: proxyConfig.nodes.map((node) => node.id === id ? { ...node, disabled: input.disabled } : node) };
      data = poolResponse();
    }
  }
  else if (method === "PUT" && path === "/proxy-pool/config") {
    if (failNextPoolEnable && input.enabled === true) {
      failNextPoolEnable = false;
      status = 400; data = { error: "Synthetic activation rejected" };
    } else {
      proxyConfig = { ...proxyConfig, ...input };
      proxyStatus = { ...proxyStatus, requested_enabled: proxyConfig.enabled, enabled: proxyConfig.enabled, auto: proxyConfig.auto, state: proxyConfig.enabled ? "ready" : "disabled", current_id: proxyConfig.enabled ? "legacy-http" : "" };
      data = poolResponse();
    }
  }
  else if (method === "POST" && path === "/proxy-pool/import") {
    if (typeof input.content !== "string") { status = 400; data = { error: "Synthetic import requires content" }; }
    else {
      const nodes = input.content.trim().split(/\r?\n/).map((line) => {
        const uri = new URL(line);
        const socks = uri.protocol === "socks5:";
        return { id: socks ? "fixture-imported" : "fixture-imported-http", name: socks ? "Synthetic imported SOCKS exit" : "Synthetic imported HTTP exit", type: socks ? "socks5" : "http", server: uri.hostname, port: Number(uri.port), sticky_minutes: 0, credentials_set: !!uri.username, disabled: false };
      });
      proxyConfig = { ...proxyConfig, nodes: [...proxyConfig.nodes, ...nodes] };
      data = { ...poolResponse(), accepted: nodes.length, rejected: 0, added: nodes.length };
    }
  }
  else if (method === "POST" && path === "/proxy-pool/check") {
    const ids = input.node_ids ?? proxyConfig.nodes.map((node) => node.id);
    if (!Array.isArray(ids) || ids.some((id) => !proxyConfig.nodes.some((node) => node.id === id))) {
      status = 404; data = { error: "Synthetic proxy check references an unknown node" };
    } else {
      proxyStatus = { ...proxyStatus, health: ids.map((id) => ({ id, checked_at: now, healthy: true, delay_ms: 12, failures: 0 })) };
      status = 202;
      data = poolResponse();
    }
  }
  else if (method === "POST" && path === "/proxy-pool/control") {
    if (!proxyConfig.enabled) { status = 409; data = { error: "Synthetic disabled pool cannot run controls" }; }
    else if (input.action === "pin" && proxyConfig.nodes.some((node) => node.id === input.node_id && !node.disabled)) {
      proxyConfig = { ...proxyConfig, pinned_id: input.node_id };
      proxyStatus = { ...proxyStatus, current_id: input.node_id, pinned_id: input.node_id };
      data = poolResponse();
    } else if (input.action === "unpin") {
      proxyConfig = { ...proxyConfig, pinned_id: "" };
      proxyStatus = { ...proxyStatus, pinned_id: "" };
      data = poolResponse();
    } else if (input.action === "check") {
      proxyStatus = { ...proxyStatus, health: proxyConfig.nodes.filter((node) => !node.disabled).map((node) => ({ id: node.id, checked_at: now, healthy: true, delay_ms: 12, failures: 0 })) };
      data = poolResponse();
    } else { status = 400; data = { error: "Unexpected synthetic proxy action" }; }
  }
  else if (method === "GET" && (path === "/c2/listeners" || path === "/c2/sessions")) data = { items: [] };
  else if (method === "GET" && path === "/vps") data = { items: [savedSOCKS, savedSSH] };
  else if (method === "POST" && path === "/vps/7/use-egress") {
    if (proxyConfig.enabled) { status = 409; data = { error: "Disable the managed proxy pool before selecting a registered SOCKS egress" }; }
    else if (Object.keys(input).length !== 1 || input.version !== savedSOCKS.version) { status = 400; data = { error: "Synthetic exit requires only the saved version" }; }
    else if (conflictNextEgress) { conflictNextEgress = false; status = 409; data = { error: conflictMessage }; }
    else { egressApplied++; data = { ok: true, id: savedSOCKS.id, global_proxy_set: true }; }
  }
  else if (method !== "GET") {
    unexpectedMutations.push(entry);
    status = 500; data = { error: "Unexpected synthetic mutation" };
  }
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) });
});

const page = await context.newPage();
page.setDefaultTimeout(15_000);
page.on("pageerror", (error) => pageErrors.push(error.message));
const changes = (path) => mutations.filter((row) => row.path === path);
async function visit(path) {
  const response = await page.goto(origin + path);
  assert.equal(response.status(), 200, `static export contains ${path}`);
  await page.getByRole("button", { name: "Toggle Sidebar", exact: true }).first().waitFor();
}
async function clickResponse(locator, path, method = "POST", status = 200) {
  const response = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api" + path && reply.request().method() === method);
  await locator.click();
  assert.equal((await response).status(), status, `${method} ${path} returns ${status}`);
}
async function setSwitch(locator, value) {
  if ((await locator.getAttribute("aria-checked")) !== String(value)) await locator.click();
  assert.equal(await locator.getAttribute("aria-checked"), String(value));
}
async function withinViewport(locator, label) {
  const width = page.viewportSize().width;
  let box;
  const deadline = Date.now() + 5000;
  do {
    box = await locator.boundingBox();
    if (box && box.x >= -1 && box.x + box.width <= width + 1 && box.width > 0) return;
    await new Promise((done) => setTimeout(done, 25));
  } while (Date.now() < deadline);
  assert.fail(`${label} fits ${width}px: ${JSON.stringify(box)}`);
}

async function firstScreen(locator, label) {
  const box = await locator.boundingBox();
  const viewport = page.viewportSize();
  assert.ok(box && box.x >= -1 && box.x + box.width <= viewport.width + 1 && box.y >= 0 && box.y + box.height <= viewport.height + 1, `${label} is reachable without scrolling at ${viewport.width}px: ${JSON.stringify(box)}`);
}
async function switchStyle(locator) {
  return locator.evaluate((element) => {
    const thumb = element.querySelector('[data-slot="switch-thumb"]');
    return {
      background: getComputedStyle(element).backgroundColor,
      thumbOffset: thumb.getBoundingClientRect().left - element.getBoundingClientRect().left,
      thumbTranslate: getComputedStyle(thumb).translate,
      state: element.getAttribute("data-state"),
    };
  });
}
async function togglePool(value, status = 200) {
  const enabled = page.getByTestId("proxy-pool-enable");
  const response = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/proxy-pool/config" && reply.request().method() === "PUT");
  await enabled.click();
  assert.equal((await response).status(), status);
  await page.waitForFunction(({ value, status }) => {
    const toggle = document.querySelector('[data-testid="proxy-pool-enable"]');
    return toggle.getAttribute("aria-checked") === String(status === 200 ? value : !value) && !toggle.disabled;
  }, { value, status });
  assert.deepEqual(changes("/proxy-pool/config").at(-1).input, { enabled: value }, "the main switch only submits explicit enablement");
}

try {
  await page.setViewportSize({ width: 1280, height: 960 });
  await visit("/system/proxy-pool/");
  await page.getByRole("heading", { name: "HTTP / SOCKS proxy pool", exact: true }).waitFor();
  const enabled = page.getByTestId("proxy-pool-enable");
  const auto = page.getByTestId("proxy-pool-auto");
  const rotate = page.getByTestId("proxy-pool-rotate");
  const advanced = page.getByTestId("proxy-pool-advanced");
  assert.equal(await page.getByTestId("proxy-pool-legacy-imported").count(), 0, "a historical marker is never presented as a new automatic migration");
  await page.getByTestId("proxy-pool-start-help").filter({ hasText: "No nodes yet." }).waitFor();
  assert.equal(await enabled.isDisabled(), true, "an empty pool cannot be activated");
  assert.equal(await enabled.getAttribute("aria-checked"), "false");
  assert.equal(await advanced.getAttribute("open"), null, "advanced options are collapsed by default");
  await page.getByTestId("proxy-pool-counts").filter({ hasText: "0 nodes · 0 enabled · 0 disabled" }).waitFor();
  assert.equal((await page.locator("body").innerText()).includes("0 / 0"), false, "an unchecked empty pool is explained instead of showing meaningless health ratios");
  for (const width of [1280, 360]) {
    await page.setViewportSize({ width, height: 960 });
    await firstScreen(enabled, "the main pool switch");
    await firstScreen(page.getByTestId("proxy-pool-import-content"), "HTTP/SOCKS import field");
    const off = await switchStyle(enabled);
    assert.equal(off.state, "unchecked");
    assert.notEqual(off.background, "rgba(0, 0, 0, 0)", "the disabled Radix switch has a visible track");
    assert.notEqual(off.background, "transparent");
    await page.screenshot({ path: resolve(artifacts, `proxy-restoration-empty-${width}.png`), fullPage: true });
  }
  assert.deepEqual(mutations, [], "opening an empty pool never imports old nodes or activates an exit");
  await page.reload();
  await page.getByTestId("proxy-pool-start-help").filter({ hasText: "No nodes yet." }).waitFor();
  assert.deepEqual(mutations, [], "refreshing an empty pool remains read-only");
  records.push("An empty pool explains why activation is disabled; its visible switch and HTTP/SOCKS import field are on the first desktop/mobile screen");

  proxyConfig = { ...proxyConfig, nodes: [{ ...nodeHTTP, disabled: true }, nodeSOCKS] };
  await page.setViewportSize({ width: 1280, height: 960 });
  await page.reload();
  await page.getByTestId("proxy-pool-start-help").filter({ hasText: "All nodes are disabled." }).waitFor();
  assert.equal(await enabled.isDisabled(), true);
  await page.getByTestId("proxy-pool-counts").filter({ hasText: "2 nodes · 0 enabled · 2 disabled" }).waitFor();
  const http = page.getByTestId("proxy-pool-node").filter({ hasText: nodeHTTP.name });
  const socks = page.getByTestId("proxy-pool-node").filter({ hasText: nodeSOCKS.name });
  await clickResponse(http.getByRole("button", { name: "Enable proxy node", exact: true }), "/proxy-pool/nodes/legacy-http", "PUT");
  await enabled.click({ trial: true });
  assert.equal(proxyStatus.enabled, false, "enabling a node never implicitly enables the pool");
  await clickResponse(socks.getByRole("button", { name: "Enable proxy node", exact: true }), "/proxy-pool/nodes/legacy-socks", "PUT");
  await socks.getByRole("button", { name: "Disable proxy node", exact: true }).waitFor();
  await clickResponse(socks.getByRole("button", { name: "Disable proxy node", exact: true }), "/proxy-pool/nodes/legacy-socks", "PUT");
  await socks.getByRole("button", { name: "Enable proxy node", exact: true }).waitFor();
  assert.deepEqual(changes("/proxy-pool/nodes/legacy-socks").map((row) => row.input), [{ disabled: false }, { disabled: true }]);
  assert.equal(changes("/proxy-pool/config").length, 0);
  records.push("All-disabled pools explain the separate node and pool controls; node toggles never turn on the pool");

  const offStyle = await switchStyle(enabled);
  failNextPoolEnable = true;
  await togglePool(true, 400);
  assert.equal(proxyStatus.enabled, false, "failed activation preserves the disabled runtime");
  assert.equal(await page.getByTestId("proxy-pool-state").innerText(), "Pool is off");
  await togglePool(true);
  await rotate.click({ trial: true });
  await page.waitForFunction((off) => {
    const toggle = document.querySelector('[data-testid="proxy-pool-enable"]');
    const thumb = toggle.querySelector('[data-slot="switch-thumb"]');
    const trackBox = toggle.getBoundingClientRect();
    const thumbBox = thumb.getBoundingClientRect();
    // Tailwind v4 uses the independent translate property, so transform can
    // stay "none" even when the thumb has visibly moved. Measure its geometry
    // relative to the track and wait until it reaches the checked end.
    return getComputedStyle(toggle).backgroundColor !== off.background
      && thumbBox.left - trackBox.left > off.thumbOffset + 8
      && Math.abs(trackBox.right - thumbBox.right) <= 3;
  }, offStyle);
  assert.equal((await switchStyle(enabled)).state, "checked", "the main switch uses Radix data-state for its visual state");
  assert.equal(proxyStatus.enabled, true, "the main switch takes effect without a second save action");
  records.push("Activation errors keep the switch off; successful activation changes both the track and thumb and only submits enabled");

  await advanced.locator("summary").click();
  await page.getByText("Leave mihomo empty for HTTP, HTTPS and SOCKS5 nodes. Other protocols require an installed executable. Saving never changes the macOS system proxy.", { exact: true }).waitFor();
  assert.equal(await page.getByLabel("mihomo executable path", { exact: true }).inputValue(), "");
  const beforeDraft = changes("/proxy-pool/config").length;
  await setSwitch(auto, true);
  assert.equal(changes("/proxy-pool/config").length, beforeDraft, "advanced settings remain a draft until saved");
  await clickResponse(page.getByTestId("proxy-pool-save"), "/proxy-pool/config", "PUT");
  const savedSettings = changes("/proxy-pool/config").at(-1).input;
  assert.equal(Object.hasOwn(savedSettings, "enabled"), false, "saving advanced options cannot overwrite a later pool toggle");
  assert.equal(savedSettings.auto, true);
  assert.equal(savedSettings.mihomo_path, "", "HTTP/SOCKS activation accepts an empty mihomo path");
  assert.equal(proxyStatus.enabled, true);
  assert.equal(proxyConfig.nodes.find((node) => node.id === nodeSOCKS.id).disabled, true);
  await advanced.locator("summary").click();
  await clickResponse(socks.getByTestId("proxy-pool-node-check"), "/proxy-pool/check", "POST", 202);
  assert.deepEqual(changes("/proxy-pool/check").at(-1).input, { node_ids: [nodeSOCKS.id] }, "a disabled node can be tested by itself without checking its peers");
  await clickResponse(page.getByTestId("proxy-pool-check-all"), "/proxy-pool/check", "POST", 202);
  await togglePool(false);

  const importedURL = new URL("socks5://imported-proxy.example:12080");
  importedURL.username = "synthetic-user";
  importedURL.password = "synthetic-import-password";
  const importedText = "http://http-import.example:18080\n" + importedURL.toString();
  const beforeFile = mutations.length;
  await page.getByTestId("proxy-pool-import-file").setInputFiles({ name: "synthetic-http-socks.txt", mimeType: "text/plain", buffer: Buffer.from(importedText) });
  await page.waitForFunction((content) => document.querySelector('[data-testid="proxy-pool-import-content"]').value === content, importedText);
  await page.getByTestId("proxy-pool-import-report").filter({ hasText: "File loaded." }).waitFor();
  assert.equal(mutations.length, beforeFile, "choosing a file only loads the editable list, with no import or activation request");
  await clickResponse(page.getByTestId("proxy-pool-import"), "/proxy-pool/import");
  const imported = page.getByTestId("proxy-pool-node").filter({ hasText: "Synthetic imported SOCKS exit" });
  await imported.waitFor();
  await page.getByTestId("proxy-pool-node").filter({ hasText: "Synthetic imported HTTP exit" }).waitFor();
  await page.waitForFunction(() => document.querySelector('[data-testid="proxy-pool-import-content"]').value === "");
  await page.getByTestId("proxy-pool-import-report").filter({ hasText: "2 new nodes, 0 rejected" }).waitFor();
  assert.deepEqual(changes("/proxy-pool/import").at(-1).input, { content: importedText });
  assert.equal(proxyStatus.enabled, false, "explicit batch import never enables a disabled pool");
  assert.equal((await page.locator("body").innerText()).includes("synthetic-import-password"), false, "imported credentials never appear in the node display");
  await page.reload();
  await imported.waitFor();
  assert.equal(await enabled.getAttribute("aria-checked"), "false", "refresh preserves explicit pool disablement after import");
  await togglePool(true);
  await clickResponse(imported.getByRole("button", { name: "Pin proxy node", exact: true }), "/proxy-pool/control");
  await imported.getByRole("button", { name: "Unpin proxy node", exact: true }).waitFor();
  assert.deepEqual(changes("/proxy-pool/control").at(-1).input, { action: "pin", node_id: "fixture-imported" });
  assert.equal(await rotate.isDisabled(), true, "pinning prevents rotation until explicitly unpinned");
  await clickResponse(imported.getByRole("button", { name: "Unpin proxy node", exact: true }), "/proxy-pool/control");
  await rotate.click({ trial: true });
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 960 });
    await withinViewport(socks.getByTestId("proxy-pool-node-toggle"), "saved node toggle");
    await page.screenshot({ path: resolve(artifacts, `proxy-restoration-pool-${width}.png`), fullPage: true });
  }
  records.push("Advanced saves preserve enablement; file selection stays local until explicit HTTP/SOCKS import, and refresh plus pin/unpin preserve operator choices");
  await togglePool(false);
  assert.equal(proxyStatus.enabled, false, "the managed pool is explicitly disabled before selecting a VPS exit");
  assert.equal(proxyConfig.nodes.find((node) => node.id === nodeSOCKS.id).disabled, true);

  const beforeVPS = mutations.length;
  await visit("/function/control/?tab=vps");
  await page.getByRole("tab", { name: "Registered VPS hosts", exact: true }).waitFor();
  await page.getByRole("button", { name: savedSSH.label, exact: true }).click();
  assert.equal(await page.getByTestId("vps-use-egress").count(), 0, "SSH registrations do not expose SOCKS exit activation");
  await page.getByRole("button", { name: savedSOCKS.label, exact: true }).click();
  const useEgress = page.getByTestId("vps-use-egress");
  await useEgress.waitFor();
  assert.equal(await useEgress.innerText(), "Use as global exit");
  await useEgress.click({ trial: true });
  assert.equal(mutations.length, beforeVPS, "opening or selecting a saved VPS never activates an exit");
  // The existing VPS form labels are visual rather than htmlFor-linked. Its
  // first fieldset input is the name; lock the fixture value before editing it.
  const name = page.locator("fieldset input").first();
  assert.equal(await name.inputValue(), savedSOCKS.label);
  await name.fill("Synthetic unsaved SOCKS name");
  assert.equal(await useEgress.isDisabled(), true, "unsaved destination metadata cannot activate the saved exit");
  assert.equal(await useEgress.getAttribute("title"), "Save changes before using this SOCKS exit");
  await name.fill(savedSOCKS.label);
  await useEgress.click({ trial: true });
  const socksPassword = page.locator('fieldset input[type="password"]').nth(1);
  await socksPassword.fill("synthetic-unsaved-password");
  assert.equal(await useEgress.isDisabled(), true, "unsaved credentials must be saved before exit activation");
  await socksPassword.fill("");
  await useEgress.click({ trial: true });
  assert.equal(mutations.length, beforeVPS, "editing and reverting the form sends no write");
  page.once("dialog", (dialog) => dialog.dismiss());
  await useEgress.click();
  assert.equal(changes("/vps/7/use-egress").length, 0, "cancelling confirmation never changes the global exit");
  page.once("dialog", (dialog) => dialog.accept());
  await clickResponse(useEgress, "/vps/7/use-egress");
  await page.getByRole("status").filter({ hasText: "The global proxy now uses this saved SOCKS host. LLM and search proxies are unchanged." }).waitFor();
  assert.deepEqual(changes("/vps/7/use-egress").at(-1).input, { version: savedSOCKS.version });
  assert.equal(egressApplied, 1);
  records.push("Only a saved enabled SOCKS registration can become the global exit, after explicit confirmation with its saved version");

  conflictNextEgress = true;
  page.once("dialog", (dialog) => dialog.accept());
  await clickResponse(useEgress, "/vps/7/use-egress", "POST", 409);
  await page.getByRole("alert").filter({ hasText: conflictMessage }).waitFor();
  assert.equal(egressApplied, 1, "a version conflict does not apply a second exit change");
  assert.deepEqual(changes("/vps/7/use-egress").map((row) => row.input), [{ version: 3 }, { version: 3 }]);
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 960 });
    await withinViewport(useEgress, "saved SOCKS exit action");
    await page.screenshot({ path: resolve(artifacts, `proxy-restoration-vps-${width}.png`), fullPage: true });
  }
  records.push("A 409 from saved SOCKS activation is displayed and leaves the previous applied exit unchanged");

  assert.deepEqual(unexpectedMutations, [], "checks never start listeners, run VPS commands, save credentials or dispatch tasks");
  assert.deepEqual(externalRequests, [], "every browser request stays on the disposable static fixture");
  assert.deepEqual(pageErrors, [], "no uncaught browser errors on restored proxy pages");
} catch (error) {
  await page.screenshot({ path: resolve(artifacts, "proxy-restoration-failure.png"), fullPage: true }).catch(() => {});
  throw error;
} finally {
  await writeFile(resolve(artifacts, "proxy-restoration-results.json"), JSON.stringify({ records, pageErrors, apiRequests: requests.length, mutations: mutations.map(({ method, path }) => ({ method, path })), unexpectedMutations: unexpectedMutations.map(({ method, path }) => ({ method, path })), externalRequests }, null, 2) + "\n");
  await browser.close();
  await new Promise((done) => server.close(done));
}
console.log(records.join("\n"));
