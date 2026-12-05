// Run against the production static export in CI. All API responses are synthetic;
// this exercises rendered geometry and user interactions without a live backend.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { readFile, stat, mkdir, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { resolve, extname } from "node:path";

const require = createRequire(process.env.OPENAI_UI_PLAYWRIGHT ?? import.meta.url);
const { chromium } = require("playwright");
const root = resolve("out");
const artifacts = resolve("ui-artifacts");
await mkdir(artifacts, { recursive: true });
const mime = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".json": "application/json", ".svg": "image/svg+xml", ".png": "image/png", ".woff2": "font/woff2" };
const server = createServer(async (req, res) => {
  try {
    let path = resolve(root, "." + decodeURIComponent(new URL(req.url, "http://localhost").pathname));
    if (path !== root && !path.startsWith(root + "/")) throw new Error("outside export");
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
  localStorage.setItem("openai_token", "synthetic-layout-fixture");
  localStorage.setItem("openai.locale", "en");
});
const agent = { id: "1", key: "worker", name: "Worker", role: "worker", enabled: true, builtin: true, description: "Synthetic layout fixture" };
const mcpName = "Synthetic MCP with a deliberately long integration name";
let servers = [{ id: 1, name: mcpName, transport: "stdio", command: "synthetic", args: [], env: {}, enabled: true, tools: [], last_connect_ok: false, last_connect_err: "A long synthetic connection failure: " + "unavailable ".repeat(30) }];
let failVisibility = true;
let releaseVisibility;
let visibilityGate = new Promise((done) => { releaseVisibility = done; });
let deletes = 0;
const mutations = [];
const memoryTitle = "Synthetic expiring memory";
const memoryFixture = { version: 1, content: "Synthetic bounded compatibility observation", kind: "procedure", status: "active", applicability: "Synthetic fixture only", confidence: "unverified", target: "", tags: [], allowed_roles: [], origin_task_id: 0, origin_conversation_id: 0, agent_key: "", session_id: "", source_kind: "manual", source_id: "", source_version: 0, automatic: false, updated_at: "2026-12-01T00:00:00Z", use_count: 0, expires_at: "2027-01-01T00:00:00Z" };
let memories = [{ ...memoryFixture, id: 11, title: memoryTitle }, { ...memoryFixture, id: 12, title: "Synthetic disabled memory", status: "disabled" }, { ...memoryFixture, id: 13, title: "Synthetic invalid source", status: "source_invalid", automatic: true }];
const memoryWrites = [];
await context.route("**/api/**", async (route) => {
  const request = route.request();
  const path = new URL(request.url()).pathname.replace(/^\/api/, "");
  const method = request.method();
  let data = {};
  let status = 200;
  if (method !== "GET") mutations.push({ method, path });
  if (path === "/health") data = { ok: true, version: "2.4.25-synthetic-long-version-layout-fixture", isolation: { mode: "degraded", reason: "Synthetic UI fixture" } };
  else if (path === "/agents") data = { agents: [agent] };
  else if (path === "/agents/worker") data = { agent, prompt: "Synthetic prompt", visibility: { mcp: [1], skill: [] }, versions: [], variables: [], llm_profiles: [] };
  else if (path === "/mcp") data = { servers };
  else if (path === "/mcp/1" && method === "DELETE") { deletes++; servers = []; data = { deleted: 1 }; }
  else if (path === "/visibility/mcp/1") {
    if (visibilityGate) await visibilityGate;
    if (failVisibility) { status = 503; data = { error: "Synthetic unavailable permissions" }; }
    else data = { agents: ["1"] };
  }
  else if (path === "/tools") data = { tools: [{ key: "synthetic_" + "long_name_".repeat(8), description: "A long synthetic description ".repeat(50), system: true, enabled: true, calls: 12345, agents: ["worker", "synthetic_" + "agent_".repeat(20)], schema: { type: "object", properties: {} } }] };
  else if (path === "/traffic") data = { enabled: true, proxy: "http://127.0.0.1:8788", count: 1, total: 1, exchanges: [] };
  else if (path === "/traffic/hosts") data = { hosts: [] };
  else if (path === "/settings") data = { traffic_capture: true };
  else if (path === "/llm/profiles") data = { profiles: [] };
  else if (path === "/llm/pool") data = { enabled: false, chain: [] };
  else if (path === "/tasks") data = { tasks: [] };
  else if (path === "/companies") data = [];
  else if (path === "/skills") data = { skills: [] };
  else if (path === "/memories/settings") data = { enabled: true, auto_extract: false, global_share: false, profile_id: 0, max_entries: 5, max_tokens: 2000, max_jobs_per_hour: 3, retention_days: 90, epoch: 1, learn_after: "2026-12-01T00:00:00Z", model_available: false };
  else if (path === "/memories/learning") data = { status: "disabled", queued: 0, running: 0, processed: 0, retryable_failed: 0, stopped_failed: 0, attempts_last_hour: 0, max_calls_per_hour: 3, entry_count: memories.length, outcome_counts: {} };
  else if (path === "/memories/usage") data = { items: [] };
  else if (path === "/memories" && method === "GET") data = { items: memories, total: memories.length };
  else if (path === "/memories" && method === "POST") {
    const input = request.postDataJSON();
    memoryWrites.push({ method, input });
    data = { ...memoryFixture, ...input, id: 20 + memories.length, expires_at: input.never_expires ? null : input.expires_at || "2027-03-01T00:00:00Z" };
    memories = [...memories, data];
    status = 201;
  }
  else if (/^\/memories\/\d+$/.test(path)) {
    const id = Number(path.split("/").pop());
    const input = request.postDataJSON();
    memoryWrites.push({ method, id, input });
    if (method === "DELETE") { memories = memories.filter((entry) => entry.id !== id); data = { deleted: true }; }
    else { memories = memories.map((entry) => entry.id === id ? { ...entry, ...input, version: entry.version + 1 } : entry); data = memories.find((entry) => entry.id === id); }
  }
  if (request.headers().accept?.includes("text/event-stream")) {
    await route.fulfill({ status: 200, contentType: "text/event-stream", body: ": synthetic\n\n" });
  } else {
    await route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) });
  }
});
const page = await context.newPage();
const pageErrors = [];
page.on("pageerror", (error) => pageErrors.push(error.message));
const records = [];
async function visit(path) {
  await page.goto(origin + path);
  await page.getByRole("button", { name: "Toggle Sidebar", exact: true }).first().waitFor();
}
async function withinViewport(locator, label, minWidth = 0) {
  const viewport = page.viewportSize();
  // Drawers animate in from the edge. Check their settled geometry instead of
  // sampling the first frame of the opening transition.
  let box;
  const deadline = Date.now() + 5000;
  do {
    box = await locator.boundingBox();
    if (box && box.x >= -1 && box.x + box.width <= viewport.width + 1 && box.width >= minWidth) return;
    await new Promise((done) => setTimeout(done, 25));
  } while (Date.now() < deadline);
  assert.fail(`${label} fits ${viewport.width}px: ${JSON.stringify(box)}`);
}
try {
  await page.setViewportSize({ width: 390, height: 844 });
  await visit("/system/mcp/");
  await page.getByText("Loading visibility…", { exact: true }).waitFor();
  const grant = page.getByRole("checkbox", { name: `Allow Worker to use ${mcpName}`, exact: true });
  assert.equal(await grant.isDisabled(), true, "permissions cannot be changed while loading");
  assert.equal(await page.getByText("No agents can use this MCP until visibility is granted.", { exact: true }).count(), 0);
  releaseVisibility();
  visibilityGate = null;
  await page.getByText("Could not load agent visibility. Retry before changing permissions.", { exact: true }).waitFor();
  assert.equal(await grant.isDisabled(), true, "failed grants are not rendered as editable empty grants");
  failVisibility = false;
  await page.getByRole("button", { name: "Retry", exact: true }).click();
  await page.locator('[role="checkbox"][aria-checked="true"]').waitFor();
  assert.equal(await grant.isChecked(), true, "retry restores the existing grant");
  assert.deepEqual(mutations, [], "inspection and retry never alter permissions");
  records.push("MCP visibility loading, failure, retry and existing grants");

  for (const width of [360, 390, 768, 1280, 1920]) {
    await page.setViewportSize({ width, height: 900 });
    await visit("/system/mcp/");
    await page.locator('[role="checkbox"][aria-checked="true"]').waitFor();
    const remove = page.getByRole("button", { name: `Delete MCP server "${mcpName}"?`, exact: true });
    await withinViewport(remove, "MCP delete action");
    const geometry = await remove.evaluate((button) => {
      const box = button.getBoundingClientRect(), card = button.closest('[data-slot="card"]').getBoundingClientRect();
      return box.left >= card.left && box.right <= card.right;
    });
    assert.ok(geometry, "long MCP names and failures do not push actions outside the card");
    await remove.click();
    await page.getByRole("alertdialog").waitFor();
    assert.equal(deletes, 0, "opening confirmation does not delete a server");
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    await page.getByText(mcpName, { exact: true }).click();
    const sheet = page.locator('[data-slot="sheet-content"]');
    await withinViewport(sheet, "MCP editor", Math.min(width, 380));
    await sheet.getByRole("tab", { name: "Tools", exact: true }).click();
    const editorDelete = sheet.getByRole("button", { name: "Delete", exact: true });
    await withinViewport(editorDelete, "persistent editor delete action");
    await editorDelete.click();
    await page.getByRole("alertdialog").waitFor();
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    await sheet.waitFor({ state: "visible" });
    assert.equal(await sheet.getAttribute("data-state"), "open", "cancelling preserves the open editor state");
    await withinViewport(editorDelete, "cancel keeps the editor open");
    assert.equal(deletes, 0, "cancelling inside the editor does not delete");
    await page.keyboard.press("Escape");

    await visit("/system/tools/");
    const tool = page.locator('button').filter({ hasText: "A long synthetic description" });
    await tool.waitFor();
    await withinViewport(tool, "long tool card");
    await tool.click();
    await withinViewport(page.locator('[data-slot="sheet-content"]'), "system tool editor", Math.min(width, 380));
    await page.keyboard.press("Escape");
    await page.getByRole("tab", { name: "Custom tools", exact: true }).click();
    await page.getByRole("button", { name: "Create custom tool", exact: true }).click();
    await withinViewport(page.locator('[data-slot="sheet-content"]'), "custom tool editor", Math.min(width, 380));
    await page.keyboard.press("Escape");

    await visit("/system/agents/");
    await page.locator('button').filter({ hasText: "Synthetic layout fixture" }).click();
    await withinViewport(page.locator('[data-slot="sheet-content"]'), "agent editor", Math.min(width, 380));
    await withinViewport(page.locator('#llm-profile'), "agent model selector");
    await page.keyboard.press("Escape");

    await visit("/system/llm/");
    await page.getByRole("button", { name: "Create", exact: true }).click();
    await withinViewport(page.locator('[data-slot="sheet-content"]'), "model profile editor", Math.min(width, 380));
    await page.keyboard.press("Escape");

    await visit("/function/traffic/");
    await withinViewport(page.getByRole("button", { name: "Import HAR", exact: true }), "HAR import");
    await withinViewport(page.getByRole("button", { name: "Export HAR", exact: true }), "HAR export");
    await page.screenshot({ path: resolve(artifacts, `traffic-${width}.png`) });
    records.push(`MCP cards, delete confirmation, editor footer, tool/agent drawers and HAR actions at ${width}px`);
  }
  await visit("/system/mcp/");
  await page.getByRole("button", { name: `Delete MCP server "${mcpName}"?`, exact: true }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete", exact: true }).click();
  await page.getByText(mcpName, { exact: true }).waitFor({ state: "detached" });
  assert.equal(deletes, 1, "confirmation sends exactly one delete request");
  assert.deepEqual(mutations, [{ method: "DELETE", path: "/mcp/1" }]);
  assert.deepEqual(pageErrors, [], "no uncaught browser errors");
  records.push("Confirmed deletion executes exactly once; no permission mutation");

  await visit("/function/memories/");
  const expiringRow = page.getByRole("row").filter({ hasText: memoryTitle });
  const memoryEditor = page.locator('[data-slot="card"]').filter({ has: page.locator("#memory-title") });
  const neverExpires = memoryEditor.getByRole("switch", { name: "Never expire", exact: true });
  const expiryInput = page.getByLabel("Expiry (local time)", { exact: true });
  const saveMemory = memoryEditor.getByRole("button", { name: "Save", exact: true });
  const closeMemory = memoryEditor.getByRole("button", { name: "Close", exact: true });
  async function saveMemoryDraft() {
    const response = page.waitForResponse((response) => /\/api\/memories(?:\/\d+)?$/.test(new URL(response.url()).pathname) && ["POST", "PATCH"].includes(response.request().method()));
    await saveMemory.click();
    await response;
    await saveMemory.click({ trial: true });
  }

  // A mistaken list click only opens a draft. Closing must not write anything.
  await expiringRow.getByRole("button", { name: "Never expire", exact: true }).click();
  assert.equal(await neverExpires.getAttribute("aria-checked"), "true");
  assert.equal(memoryWrites.length, 0, "expiry actions are not committed on a list click");
  await closeMemory.click();
  assert.equal(memoryWrites.length, 0, "closing discards the accidental expiry draft");
  await expiringRow.getByRole("button", { name: "Never expire", exact: true }).waitFor();

  await expiringRow.getByRole("button", { name: "Never expire", exact: true }).click();
  await saveMemoryDraft();
  await expiringRow.getByRole("button", { name: "Set expiry", exact: true }).waitFor();
  assert.equal(memoryWrites[0].method, "PATCH");
  assert.equal(memoryWrites[0].input.expires_at, null);
  await visit("/function/memories/");
  await expiringRow.getByRole("button", { name: "Set expiry", exact: true }).waitFor();

  // Permanent entries remain fully editable, including after a page reload.
  await expiringRow.getByRole("button", { name: "Edit", exact: true }).click();
  assert.equal(await neverExpires.getAttribute("aria-checked"), "true");
  await page.getByLabel("Experience content", { exact: true }).fill("Updated synthetic permanent observation");
  await saveMemoryDraft();
  await expiringRow.getByRole("button", { name: "Set expiry", exact: true }).waitFor();
  assert.equal(memoryWrites.at(-1).input.content, "Updated synthetic permanent observation");
  assert.equal(memoryWrites.at(-1).input.expires_at, null);
  await closeMemory.click();

  const localDate = "2031-06-15T09:30:45";
  const utcDate = "2031-06-15T01:30:45.000Z";
  const writesBeforeExpiryDraft = memoryWrites.length;
  await expiringRow.getByRole("button", { name: "Set expiry", exact: true }).click();
  assert.equal(await neverExpires.getAttribute("aria-checked"), "false");
  assert.equal(await expiryInput.isEnabled(), true);
  assert.equal(await saveMemory.isDisabled(), true, "an existing entry needs a date or Never expire");
  await expiryInput.fill(localDate);
  await neverExpires.click();
  assert.equal(await expiryInput.isDisabled(), true);
  await neverExpires.click();
  assert.equal(await expiryInput.inputValue(), localDate, "toggling permanence retains the draft date");
  await closeMemory.click();
  assert.equal(memoryWrites.length, writesBeforeExpiryDraft, "closing a restored-expiry draft does not save it");
  await expiringRow.getByRole("button", { name: "Set expiry", exact: true }).waitFor();

  await expiringRow.getByRole("button", { name: "Set expiry", exact: true }).click();
  await expiryInput.fill(localDate);
  await saveMemoryDraft();
  await expiringRow.getByRole("button", { name: "Never expire", exact: true }).waitFor();
  assert.equal(memoryWrites.at(-1).input.expires_at, utcDate, "local date picker values are saved as UTC instants");
  await visit("/function/memories/");
  await expiringRow.getByRole("button", { name: "Edit", exact: true }).click();
  assert.equal(await expiryInput.inputValue(), localDate, "restored expiry survives a reload in local time");
  assert.equal(await page.getByLabel("Experience content", { exact: true }).inputValue(), "Updated synthetic permanent observation");
  await closeMemory.click();

  const invalidRow = page.getByRole("row").filter({ hasText: "Synthetic invalid source" });
  assert.equal(await invalidRow.getByRole("button", { name: "Never expire", exact: true }).count(), 0);
  assert.equal(await invalidRow.getByRole("button", { name: "Set expiry", exact: true }).count(), 0);
  assert.equal(await invalidRow.getByRole("button", { name: "Edit", exact: true }).isDisabled(), true, "invalid sources remain protected");

  await page.getByRole("button", { name: "Add memory entry", exact: true }).click();
  await page.getByLabel("Title", { exact: true }).fill("Synthetic permanent memory");
  await page.getByLabel("Experience content", { exact: true }).fill("Synthetic permanent compatibility observation");
  await neverExpires.click();
  assert.equal(await expiryInput.isDisabled(), true);
  await saveMemoryDraft();
  const permanentRow = page.getByRole("row").filter({ hasText: "Synthetic permanent memory" });
  await permanentRow.getByRole("button", { name: "Set expiry", exact: true }).waitFor();
  const create = memoryWrites.find((write) => write.method === "POST");
  assert.equal(create.input.never_expires, true);
  assert.equal(create.input.expires_at, null);

  await page.getByRole("button", { name: "Add memory entry", exact: true }).click();
  await page.getByLabel("Title", { exact: true }).fill("Synthetic default retention memory");
  await page.getByLabel("Experience content", { exact: true }).fill("Synthetic default retention observation");
  assert.equal(await neverExpires.getAttribute("aria-checked"), "false");
  await saveMemoryDraft();
  await page.getByRole("row").filter({ hasText: "Synthetic default retention memory" }).getByRole("button", { name: "Never expire", exact: true }).waitFor();
  const defaultCreate = memoryWrites.filter((write) => write.method === "POST").at(-1);
  assert.equal(defaultCreate.input.never_expires, false, "ordinary creation retains default retention");

  const disabledRow = page.getByRole("row").filter({ hasText: "Synthetic disabled memory" });
  await disabledRow.getByRole("button", { name: "Never expire", exact: true }).click();
  await saveMemoryDraft();
  await disabledRow.getByRole("button", { name: "Set expiry", exact: true }).waitFor();
  assert.equal(memoryWrites.at(-1).input.status, "disabled");
  await disabledRow.getByRole("button", { name: "Set expiry", exact: true }).click();
  await expiryInput.fill(localDate);
  await saveMemoryDraft();
  await disabledRow.getByRole("button", { name: "Never expire", exact: true }).waitFor();
  assert.equal(memoryWrites.at(-1).input.status, "disabled", "restoring an expiry does not enable a disabled entry");
  assert.equal(memoryWrites.at(-1).input.expires_at, utcDate);

  const writesBeforeCancel = memoryWrites.length;
  const versionBeforeDelete = memories.find((entry) => entry.id === 11).version;
  page.once("dialog", (dialog) => dialog.dismiss());
  await expiringRow.getByRole("button", { name: "Delete", exact: true }).click();
  assert.equal(memoryWrites.length, writesBeforeCancel);
  page.once("dialog", (dialog) => dialog.accept());
  await expiringRow.getByRole("button", { name: "Delete", exact: true }).click();
  await expiringRow.waitFor({ state: "detached" });
  assert.deepEqual(memoryWrites.at(-1), { method: "DELETE", id: 11, input: { version: versionBeforeDelete } });

  await permanentRow.getByRole("button", { name: "Set expiry", exact: true }).click();
  await expiryInput.fill(localDate);
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.screenshot({ path: resolve(artifacts, "memory-expiry-reversible-1280.png"), fullPage: true });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({ path: resolve(artifacts, "memory-controls-390.png"), fullPage: true });
  assert.deepEqual(pageErrors, []);
  records.push("Memory expiry is reversible after reload; permanent content stays editable; drafts can be cancelled; toggles retain dates; local dates round-trip to UTC; disabled/source-invalid entries stay protected; deletion requires confirmation");
  await writeFile(resolve(artifacts, "results.json"), JSON.stringify({ passed: true, records }, null, 2));
  console.log(records.join("\n"));
} catch (error) {
  await page.screenshot({ path: resolve(artifacts, "failure.png"), fullPage: true });
  await writeFile(resolve(artifacts, "failure.json"), JSON.stringify({ error: String(error), pageErrors }, null, 2));
  throw error;
} finally {
  await browser.close();
  await new Promise((done) => server.close(done));
}
