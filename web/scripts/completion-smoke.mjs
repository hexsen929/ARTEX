// CI-only interaction checks against the production static export. The server
// below serves only web/out and every API response is a synthetic fixture.
// No OpenAI process, real webhook, proxy engine or production database is used.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { mkdir, readFile, stat, writeFile } from "node:fs/promises";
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
  localStorage.setItem("openai_token", "synthetic-completion-fixture");
  localStorage.setItem("openai.locale", "en");
});
await context.route("**/*", (route) => {
  const url = new URL(route.request().url());
  return url.origin === origin ? route.continue() : route.abort();
});

const requests = [];
const mutations = [];
const records = [];
const pageErrors = [];
const now = new Date();
const resourcePoint = { at: now.toISOString(), cpu_percent: 25, memory_percent: 40, disk_percent: 50, memory_used_bytes: 4_000_000, memory_total_bytes: 10_000_000, disk_used_bytes: 50_000_000, disk_total_bytes: 100_000_000 };
const sidebarStatus = { tasks: { total: 13, running: 2, queued: 3, paused: 2, terminal: 6 }, resources: { status: "ok", interval_seconds: 5, window_seconds: 60, platform: "darwin", current: resourcePoint, history: Array.from({ length: 13 }, (_, i) => ({ ...resourcePoint, at: new Date(now.getTime() - (12 - i) * 5000).toISOString(), cpu_percent: 10 + i * 1.25 })) } };
const tasks = [
  { id: "99", name: "Synthetic older task", description: "An older task with a higher ID", status: "done", created_at: "2026-11-01T00:00:00Z" },
  { id: "12", name: "Synthetic latest task", description: "Latest by creation time", status: "paused", created_at: "2026-12-01T00:00:00Z" },
];
let channels = [{ id: 8, name: "Synthetic notification channel", kind: "dingtalk", enabled: true, mode: "realtime", rate_per_min: 20, filter: {}, config: { webhook: "https://notification.example/synthetic" } }];
let backups = [];
let shares = [];
const shareToken = "kb_" + "s".repeat(43);
const corpusDocument = { id: 1, title: "Synthetic corpus reference", path: "tgsec/synthetic-reference.md", snippet: "Synthetic reference text", content: "Synthetic reference body. Stored references are never executed.", sha256: "a".repeat(64), untrusted_reference: true };
const importReport = { imported: 1, existing_count: 2, invalid: 0, missing_content: 0, dry_run: true, errors: [] };
let proxyConfig = { enabled: false, auto: false, mihomo_path: "", health_url: "https://health.example/synthetic", health_interval_seconds: 30, health_timeout_ms: 3000, rotate_seconds: 0, exhaustion: "fail_closed", pinned_id: "", subscriptions: [], nodes: [{ id: "fixture-a", name: "Synthetic node A", type: "http", server: "127.0.0.1", port: 18080, disabled: false, credentials_set: true }, { id: "fixture-b", name: "Synthetic node B", type: "socks5", server: "127.0.0.1", port: 11080, disabled: false, credentials_set: false }] };
let proxyStatus = { requested_enabled: false, enabled: false, auto: false, state: "disabled", error: "", current_id: "", pinned_id: "", selected_at: "", checked_at: "", nodes: proxyConfig.nodes, health: [] };
const readyDependencies = { ready: true, missing_tools: [], disabled_tools: [], unavailable_runtime_tools: [], unbound_tools: [], missing_skills: [], unbound_skills: [], optional_unavailable_tools: [] };
const expertTemplates = [
  { key: "kb_curator", name: "Synthetic ready expert", description: "Synthetic ready template", prompt: "Synthetic expert prompt", tools: [], skills: [], dependencies: readyDependencies },
  { key: "code_auditor", name: "Synthetic unavailable expert", description: "Synthetic missing implementation", prompt: "Synthetic expert prompt", tools: ["synthetic_missing"], skills: [], dependencies: { ...readyDependencies, ready: false, unavailable_runtime_tools: ["synthetic_missing"] } },
  { key: "cloud", name: "Synthetic enabled unavailable expert", description: "Synthetic existing role with missing dependencies", prompt: "Synthetic expert prompt", tools: ["synthetic_missing"], skills: [], dependencies: { ...readyDependencies, ready: false, missing_tools: ["synthetic_missing"] } },
  { key: "reverser", name: "Synthetic protected built-in", description: "A same-key built-in must remain protected", prompt: "Synthetic built-in prompt", tools: [], skills: [], dependencies: readyDependencies },
  { key: "payout_analyst", name: "Synthetic repairable expert", description: "Synthetic available dependencies awaiting role bindings", prompt: "Synthetic template prompt differs from the retained role prompt", tools: ["kb_search"], skills: ["api-recon"], dependencies: { ...readyDependencies, ready: false, unbound_tools: ["kb_search"], unbound_skills: ["api-recon"] } },
];
let expertAgents = [
  { id: "101", key: "kb_curator", name: "Synthetic ready expert", role: "assistant", builtin: false, enabled: true },
  { id: "102", key: "code_auditor", name: "Synthetic unavailable expert", role: "assistant", builtin: false, enabled: false },
  { id: "103", key: "cloud", name: "Synthetic enabled unavailable expert", role: "assistant", builtin: false, enabled: true },
  { id: "104", key: "reverser", name: "Synthetic protected built-in", role: "assistant", builtin: true, enabled: true },
  { id: "105", key: "worker", name: "Worker", role: "worker", builtin: true, enabled: true },
  { id: "106", key: "payout_analyst", name: "Synthetic repairable expert", role: "assistant", builtin: false, enabled: false },
];
const expertRolePrompts = {
  payout_analyst: { agent_id: 106, prompt_id: 601, prompt: "Synthetic operator-customized payout prompt; preserve this exact role version." },
  kb_curator: { agent_id: 101, prompt_id: 602, prompt: "Synthetic independent existing curator prompt; preserve this exact role version." },
};

let armorSettings = { armor_enabled: true, armor_prompt: "SYNTHETIC-SAVED-ARMOR", armor_preset_active: "8" };
let armorPresets = [{ id: 8, name: "老魏破甲加强版", text: "SYNTHETIC-SAVED-ARMOR", size: 21 }];
await context.route("**/api/**", async (route) => {
  const request = route.request();
  const url = new URL(request.url());
  const path = url.pathname.replace(/^\/api/, "");
  const method = request.method();
  const input = ["POST", "PATCH", "PUT"].includes(method) ? request.postDataJSON() : undefined;
  requests.push({ method, path, query: Object.fromEntries(url.searchParams), input });
  if (method !== "GET") mutations.push({ method, path, input });
  let status = 200;
  let data = {};
  if (path === "/health") data = { ok: true, version: "2.4.26-synthetic", isolation: { mode: "degraded", reason: "Synthetic UI fixture" } };
  else if (path === "/sidebar-status") data = sidebarStatus;
  else if (path === "/tasks") data = { tasks, active: "" };
  else if (path === "/companies") data = [];
  else if (path === "/agents") data = { agents: expertAgents };
  else if (/^\/agents\/[^/]+$/.test(path) && method === "GET") {
    const key = path.split("/")[2];
    const saved = expertRolePrompts[key];
    data = { agent: expertAgents.find((row) => row.key === key), prompt: saved?.prompt ?? "Synthetic native prompt", versions: saved ? [{ id: saved.prompt_id, version: 9, template_text: saved.prompt, ts: now.toISOString() }] : [], variables: [], visibility: { mcp: [], skill: [] }, llm_profiles: [] };
  }
  else if (path === "/mcp") data = { servers: [] };
  else if (path === "/skills") data = { skills: [] };
  else if (path === "/tools") data = { tools: [] };
  else if (path === "/skills/missing") data = { items: [] };
  else if (path === "/skills/search") data = { hits: [{ skill: "synthetic-skill", path: "synthetic-skill/SKILL.md", category: "fixture", snippet: "Synthetic indexed skill evidence" }] };
  else if (path === "/maintenance/cleanup") data = { items: [], scan_token: "synthetic-read-only-scan", total_count: 0, total_bytes: 0 };
  else if (path === "/expert-templates" && method === "GET") data = { items: expertTemplates };
  else if (path === "/prompt-presets" && method === "GET") data = { items: [] };
  else if (path.startsWith("/prompt-presets/role/") && method === "GET") data = expertRolePrompts[path.split("/")[3]];
  else if (/^\/expert-templates\/[^/]+\/repair$/.test(path) && method === "POST") {
    const key = path.split("/")[2];
    const role = expertAgents.find((row) => row.key === key);
    const template = expertTemplates.find((row) => row.key === key);
    if (!role || role.builtin || !template) { status = 409; data = { error: "Synthetic expert bindings cannot be repaired" }; }
    else {
      const repaired_tools = [...template.dependencies.unbound_tools];
      const repaired_skills = [...template.dependencies.unbound_skills];
      const dependencies = { ...template.dependencies, unbound_tools: [], unbound_skills: [] };
      dependencies.ready = ["missing_tools", "disabled_tools", "unavailable_runtime_tools", "unbound_tools", "missing_skills", "unbound_skills"].every((field) => dependencies[field].length === 0);
      template.dependencies = dependencies;
      data = { key, repaired_tools, repaired_skills, dependencies };
    }
  }
  else if (path === "/expert-templates/disable" && method === "POST") {
    expertAgents = expertAgents.map((row) => !row.builtin && expertTemplates.some((template) => template.key === row.key) ? { ...row, enabled: false } : row);
    data = { disabled: true };
  }
  else if (/^\/expert-templates\/[^/]+\/enabled$/.test(path) && method === "POST") {
    const key = path.split("/")[2];
    const role = expertAgents.find((row) => row.key === key);
    const template = expertTemplates.find((row) => row.key === key);
    if (!role || role.builtin || (input.enabled && !template?.dependencies.ready)) { status = 409; data = { error: "Synthetic expert cannot be enabled" }; }
    else { expertAgents = expertAgents.map((row) => row.key === key ? { ...row, enabled: input.enabled } : row); data = { enabled: input.enabled }; }
  }
  else if (path === "/armor/status") data = { builtin_rules: 160, extra_rules: 0, total_rules: 160, detected: 3, rescued: 2, gave_up: 1, fallback_hit: 1, fallback_saved: 1 };
  else if (path === "/armor/rules") data = { builtin: [], builtin_n: 160, extra: [], extra_n: 0 };
  else if (path === "/armor/refusal-samples") data = { samples: [], today: 0 };
  else if (path === "/armor/fallback") data = { profile_id: 0 };
  else if (path === "/armor/presets") {
    if (method === "POST") { const preset = { id: 9, ...input, size: input.text.length }; armorPresets.push(preset); data = preset; }
    else data = { items: armorPresets };
  }
  else if (path === "/armor/presets/8/apply") { armorSettings = { ...armorSettings, armor_prompt: armorPresets[0].text, armor_preset_active: "8" }; data = { ok: true, ...armorSettings, name: armorPresets[0].name }; }
  else if (path === "/settings") {
    if (method === "PUT") armorSettings = { ...armorSettings, ...input, ...(input.armor_prompt != null ? { armor_preset_active: "" } : {}) };
    data = { notify_summary_max_runes: 300, notify_assets_max_shown: 3, ...armorSettings };
  }
  else if (path === "/notify/meta") data = { enabled: true, public_base_url: "", digest_interval_min: "5", kinds: [{ kind: "dingtalk", secret_keys: ["secret"], default_rate_per_min: 20 }], stats: { channels: channels.length, channels_on: channels.length, sent_today: 0, pending: 0, failed: 0, backlog_age_ms: 0 } };
  else if (path === "/notify/channels") data = { channels };
  else if (path === "/notify/channels/8" && method === "PATCH") { channels = channels.map((row) => ({ ...row, ...input })); data = { id: 8 }; }
  else if (path === "/notify/deliveries") data = { items: [], total: 0, page: 1, size: 20 };
  else if (path === "/kb/status") data = { total: 1, verified: 0, negative: 0, reused: 0, categories: ["methodology"], kinds: ["poc"], legacy_import_configured: false, notice: "Synthetic knowledge library" };
  else if (path === "/kb/search") data = { q: url.searchParams.get("q") ?? "", ammo: [], playbook: [{ code: "synthetic-reference", title: "Synthetic preserved reference", category: "methodology", polarity: "context", verified: false }], negative: [], stats: {}, hint: "" };
  else if (path === "/kb/config") data = { preflight: false, backfill: false, after: "" };
  else if (path === "/offline/status") data = { cve_available: true, cve_count: 213274, corpus_available: true, corpus_count: 27520, notice: "Synthetic offline data" };
  else if (path === "/cve/search") data = { items: [{ id: "CVE-2026-0001", year: 2026, vendor: "Synthetic vendor", products: "Synthetic product", published: "2026-01-01", description: "Synthetic CVE description", refs: [] }] };
  else if (path === "/offline/search") data = { items: [corpusDocument] };
  else if (path === "/offline/document") data = corpusDocument;
  else if (path === "/kb/export" && method === "GET") {
    const body = JSON.stringify({ format: "openai-kb-v1", entries: [{ code: "synthetic-reference", title: "Synthetic preserved reference", content: "Synthetic export body" }] });
    return route.fulfill({ status: 200, contentType: "application/json", headers: { "Content-Disposition": 'attachment; filename="openai-knowledge.json"', "Content-Length": String(Buffer.byteLength(body)) }, body });
  }
  else if (path === "/kb/backups" && method === "POST") { backups = [{ name: "kb-synthetic-backup.json", size: 1024, modified: now.toISOString() }]; data = { name: backups[0].name }; status = 201; }
  else if (path === "/kb/backups") data = { items: backups };
  else if (path === "/kb/share-tokens" && method === "POST") { const item = { id: "synthetic-share", name: input.name, created_at: now.toISOString(), expires_at: new Date(now.getTime() + 3_600_000).toISOString(), revoked: false }; shares = [...shares, item]; data = { item, token: shareToken, scope: "kb:export:read" }; status = 201; }
  else if (path === "/kb/share-tokens") data = { items: shares };
  else if (path === "/kb/share-tokens/synthetic-share/revoke") { shares = shares.map((row) => ({ ...row, revoked: true })); data = { ok: true }; }
  else if (path === "/kb/sync") data = { ...importReport, dry_run: input.dry_run };
  else if (path === "/proxy-pool") data = { config: proxyConfig, status: proxyStatus };
  else if (path === "/proxy-pool/config" && method === "PUT") { proxyConfig = { ...proxyConfig, ...input }; proxyStatus = { ...proxyStatus, requested_enabled: proxyConfig.enabled, enabled: proxyConfig.enabled, auto: proxyConfig.auto, state: proxyConfig.enabled ? "ready" : "disabled", current_id: proxyConfig.enabled ? "fixture-a" : "" }; data = { config: proxyConfig, status: proxyStatus }; }
  else if (path === "/proxy-pool/check" && method === "POST") { proxyStatus = { ...proxyStatus, checked_at: now.toISOString(), health: input.node_ids.map((id) => ({ id, checked_at: now.toISOString(), healthy: true, delay_ms: 12, failures: 0 })) }; status = 202; data = { config: proxyConfig, status: proxyStatus }; }
  else if (path === "/proxy-pool/control") {
    if (input.action === "rotate") proxyStatus = { ...proxyStatus, current_id: "fixture-b" };
    if (input.action === "pin") proxyStatus = { ...proxyStatus, current_id: input.node_id, pinned_id: input.node_id };
    if (input.action === "unpin") proxyStatus = { ...proxyStatus, pinned_id: "" };
    if (input.action === "check") proxyStatus = { ...proxyStatus, checked_at: now.toISOString(), health: proxyConfig.nodes.map((node) => ({ id: node.id, checked_at: now.toISOString(), healthy: true, delay_ms: 12, failures: 0 })) };
    if (input.action === "auto_on" || input.action === "auto_off") { proxyConfig = { ...proxyConfig, auto: input.action === "auto_on" }; proxyStatus = { ...proxyStatus, auto: proxyConfig.auto }; }
    data = { config: proxyConfig, status: proxyStatus };
  }
  else if (path === "/proxy-pool/import") { proxyConfig = { ...proxyConfig, nodes: [...proxyConfig.nodes, { id: "fixture-imported", name: "Synthetic imported node", type: "http", server: "127.0.0.1", port: 19880, disabled: false, credentials_set: true }] }; data = { config: proxyConfig, status: proxyStatus }; }
  else if (path === "/sessions") data = { sessions: [], count: 0 };
  else if (path === "/tunnels") data = { tunnels: [], count: 0 };
  else if (path === "/intranet/credentials") data = { credentials: [] };
  else if (path === "/credential-inventory" && method === "GET") data = { items: [], total: 0, limit: 25, offset: 0 };
  else if (/^\/tasks\/\d+\/pending-scope$/.test(path)) data = { items: [] };
  else if (/^\/tasks\/\d+\/honeypot-signals$/.test(path)) data = { items: [], unassessed_services: 0, caveat: "Synthetic observations only" };
  else if (path === "/intranet/topology") data = { nodes: [], edges: [] };
  else if (path === "/assets/counts") data = { root_domain: 0, ip: 0, subdomain: 0, app: 0, service: 0, endpoint: 0 };
  else if (path === "/assets") data = { count: 0, total: 0, assets: [] };
  else if (path === "/exploration/graph") data = { nodes: [], edges: [] };
  else if (path === "/exploration/intents") data = { items: [], has_more: false };
  else if (path === "/exploration/main-sessions") data = { sessions: [], current: 0 };
  else if (path === "/exploration/activity/history") data = { items: [], snapshot_cursor: 0, earliest_cursor: 0, has_more: false };
  else if (path === "/exploration/tokens") data = { workers: [], sessions: [], total: { input: 0, output: 0, cache: 0 } };
  if (request.headers().accept?.includes("text/event-stream")) return route.fulfill({ status: 200, contentType: "text/event-stream", body: ": synthetic\n\n" });
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) });
});

const page = await context.newPage();
page.setDefaultTimeout(15_000);
page.on("pageerror", (error) => pageErrors.push(error.message));
async function visit(path) {
  const response = await page.goto(origin + path);
  assert.equal(response.status(), 200, `static export contains ${path}`);
  await page.getByRole("button", { name: "Toggle Sidebar", exact: true }).first().waitFor();
}
async function withinViewport(locator, label) {
  const width = page.viewportSize().width;
  let box;
  const until = Date.now() + 5000;
  do {
    box = await locator.boundingBox();
    if (box && box.x >= -1 && box.x + box.width <= width + 1 && box.width > 0) return;
    await new Promise((done) => setTimeout(done, 25));
  } while (Date.now() < until);
  assert.fail(`${label} fits ${width}px: ${JSON.stringify(box)}`);
}
async function clickResponse(locator, pathname, method = "POST") {
  const response = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api" + pathname && reply.request().method() === method);
  await locator.click();
  assert.ok((await response).ok(), `${method} ${pathname} succeeds`);
}
function changes(path) { return mutations.filter((row) => row.path === path); }
async function setSwitch(locator, checked) {
  if ((await locator.getAttribute("aria-checked")) !== String(checked)) await locator.click();
  assert.equal(await locator.getAttribute("aria-checked"), String(checked));
}
async function waitForRequest(predicate, label) {
  const until = Date.now() + 5000;
  while (!requests.some(predicate) && Date.now() < until) await new Promise((done) => setTimeout(done, 25));
  assert.ok(requests.some(predicate), label);
}

try {
  await page.setViewportSize({ width: 1280, height: 960 });
  await visit("/system/kb/");
  // The title and code are sibling text in this button, so match its accessible
  // name rather than requiring the entire combined text to equal the title.
  await page.getByRole("button", { name: /Synthetic preserved reference/ }).waitFor();
  await page.getByRole("button", { name: "Search offline CVE", exact: true }).waitFor({ state: "visible" });
  assert.deepEqual(mutations, [], "opening knowledge and offline-resource views performs no mutation");
  await page.getByRole("textbox", { name: "Offline query", exact: true }).fill("CVE-2026-0001");
  await clickResponse(page.getByRole("button", { name: "Search offline CVE", exact: true }), "/cve/search", "GET");
  await page.locator("pre").filter({ hasText: "Synthetic CVE description" }).waitFor();
  assert.equal(requests.filter((row) => row.path === "/cve/search").at(-1).query.q, "CVE-2026-0001");
  await page.getByRole("textbox", { name: "Offline query", exact: true }).fill("synthetic reference");
  await clickResponse(page.getByRole("button", { name: "Search corpus", exact: true }), "/offline/search", "GET");
  await page.getByRole("button").filter({ hasText: corpusDocument.title }).click();
  await page.locator("article").filter({ hasText: corpusDocument.content }).waitFor();
  assert.deepEqual(mutations, [], "offline CVE/corpus search and document reading stay read-only");
  records.push("Knowledge and offline CVE/corpus reading use the entered query and never mutate data");
  const downloadEvent = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export knowledge JSON", exact: true }).click();
  const download = await downloadEvent;
  assert.equal(download.suggestedFilename(), "openai-knowledge.json");
  assert.equal(await download.failure(), null);
  await page.getByText("Knowledge download complete", { exact: true }).waitFor();
  assert.equal(await page.getByRole("progressbar", { name: "Knowledge download progress", exact: true }).evaluate((element) => element.value === element.max && element.max > 1), true, "known-length exports reach the actual byte total");
  assert.deepEqual(mutations, [], "knowledge exports only read data");
  records.push("Knowledge export triggers a file download and reaches the known byte total in its progress indicator");

  await clickResponse(page.getByRole("button", { name: "Create backup", exact: true }), "/kb/backups");
  await page.getByText("kb-synthetic-backup.json", { exact: false }).waitFor();
  assert.equal(changes("/kb/backups").length, 1);
  page.once("dialog", (dialog) => dialog.accept("Synthetic read-only share"));
  await clickResponse(page.getByRole("button", { name: "Create 60-minute read-only share", exact: true }), "/kb/share-tokens");
  const tokenField = page.locator("textarea[readonly]");
  await tokenField.waitFor();
  assert.equal(await tokenField.inputValue(), shareToken);
  assert.deepEqual(changes("/kb/share-tokens")[0].input, { name: "Synthetic read-only share", ttl_minutes: 60 });
  await page.getByRole("button", { name: "Hide token", exact: true }).click();
  await tokenField.waitFor({ state: "detached" });
  await clickResponse(page.getByRole("button", { name: "Revoke", exact: true }), "/kb/share-tokens/synthetic-share/revoke");
  await page.getByRole("button", { name: "Revoke", exact: true }).waitFor({ state: "detached" });
  records.push("Backup creation is explicit; read-only shares request a 60-minute TTL and expose hide/revoke controls");

  await page.getByRole("button", { name: "Remote read-only sync", exact: true }).click();
  await page.getByRole("textbox", { name: "Remote export URL", exact: true }).fill("https://remote.example/api/kb/export");
  await page.getByLabel("Remote export token", { exact: true }).fill("synthetic-read-only-export-token");
  await clickResponse(page.getByRole("button", { name: "Preview remote sync", exact: true }), "/kb/sync");
  assert.equal(changes("/kb/sync").at(-1).input.dry_run, true);
  assert.equal(changes("/kb/sync").filter((row) => !row.input.dry_run).length, 0);
  const sync = page.getByRole("button", { name: "Sync remote library", exact: true });
  await sync.click({ trial: true });
  await page.getByLabel("Remote export token", { exact: true }).fill("synthetic-changed-export-token");
  assert.equal(await sync.isDisabled(), true, "changing the remote source/token invalidates the previous import preview");
  await clickResponse(page.getByRole("button", { name: "Preview remote sync", exact: true }), "/kb/sync");
  page.once("dialog", (dialog) => dialog.accept());
  await clickResponse(sync, "/kb/sync");
  await page.waitForFunction(() => document.querySelector('input[aria-label="Remote export token"]').value === "");
  assert.equal(changes("/kb/sync").filter((row) => !row.input.dry_run).length, 1);
  assert.equal(changes("/kb/sync").at(-1).input.token, "synthetic-changed-export-token");
  records.push("Remote preview is read-only, source edits invalidate it, and confirmed sync clears the export token");

  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 960 });
    await visit("/system/kb/");
    await withinViewport(page.getByRole("button", { name: "Create backup", exact: true }), "knowledge backup action");
    await withinViewport(page.getByRole("button", { name: "Create 60-minute read-only share", exact: true }), "knowledge share action");
    await page.screenshot({ path: resolve(artifacts, `completion-kb-${width}.png`), fullPage: true });
    await visit("/system/notify/");
    await page.getByText("Synthetic notification channel", { exact: true }).click();
    const sheet = page.locator('[data-slot="sheet-content"]');
    await withinViewport(sheet, "notification event editor");
    const finding = sheet.getByRole("switch", { name: "New findings", exact: true });
    const task = sheet.getByRole("switch", { name: "Task completion summary", exact: true });
    const goal = sheet.getByRole("switch", { name: "Each proven goal achieved", exact: true });
    const expected = channels[0].filter;
    assert.equal(await finding.getAttribute("aria-checked"), String(expected.on_finding_created ?? true));
    assert.equal(await task.getAttribute("aria-checked"), String(expected.on_task_completed ?? false));
    assert.equal(await goal.getAttribute("aria-checked"), String(expected.on_goal_met ?? false));
    const count = changes("/notify/channels/8").length;
    await task.click();
    await goal.click();
    assert.equal(await finding.getAttribute("aria-checked"), String(expected.on_finding_created ?? true), "event switches are independent");
    await page.keyboard.press("Escape");
    await sheet.waitFor({ state: "hidden" });
    assert.equal(changes("/notify/channels/8").length, count, "closing an edited event draft sends no patch");
    await page.getByText("Synthetic notification channel", { exact: true }).click();
    assert.equal(await task.getAttribute("aria-checked"), String(expected.on_task_completed ?? false), "cancelled task-event draft is discarded");
    assert.equal(await goal.getAttribute("aria-checked"), String(expected.on_goal_met ?? false), "cancelled goal-event draft is discarded");
    await setSwitch(finding, false);
    await setSwitch(task, true);
    await setSwitch(goal, false);
    await withinViewport(task, "task completion switch");
    await page.screenshot({ path: resolve(artifacts, `completion-notify-${width}.png`), fullPage: true });
    await clickResponse(sheet.getByRole("button", { name: "Save", exact: true }), "/notify/channels/8", "PATCH");
    await sheet.waitFor({ state: "hidden" });
    const filter = changes("/notify/channels/8").at(-1).input.filter;
    assert.equal(filter.on_finding_created, false);
    assert.equal(filter.on_task_completed, true);
    assert.equal(filter.on_goal_met, false);
    records.push(`Knowledge controls and independently saved/cancelled notification-event drafts at ${width}px`);
  }

  await page.setViewportSize({ width: 1280, height: 960 });
  await visit("/function/intranet/?tab=sessions");
  const scope = page.getByTestId("intranet-task-scope");
  await scope.filter({ hasText: "#12" }).waitFor();
  await page.waitForURL((url) => url.searchParams.get("task") === "12");
  await waitForRequest((row) => row.path === "/sessions" && row.query.task_id === "12", "the initial workspace loads only its task Shell sessions");
  const select = page.locator("#intranet-task");
  await select.click();
  await page.getByRole("option").filter({ hasText: "#99" }).click();
  await scope.filter({ hasText: "#99" }).waitFor();
  await page.waitForURL((url) => url.searchParams.get("task") === "99");
  await page.getByRole("tab", { name: "Host topology", exact: true }).click();
  await page.waitForURL((url) => url.searchParams.get("tab") === "topology");
  await waitForRequest((row) => row.path === "/intranet/topology" && row.query.task_id === "99", "the selected task scopes the host topology");
  await page.getByRole("button", { name: "Host resources", exact: true }).click();
  const graph = page.getByRole("img", { name: "CPU, memory and disk utilization over the last minute", exact: true });
  await graph.waitFor();
  await withinViewport(graph, "one-minute host resource chart");
  await page.getByText("25.0%", { exact: true }).waitFor();
  await page.getByText("40.0%", { exact: true }).waitFor();
  await page.getByText("50.0%", { exact: true }).waitFor();
  assert.deepEqual(await page.locator("[data-navigation-group]").evaluateAll((elements) => [...new Set(elements.map((element) => element.getAttribute("data-navigation-group")))].sort()), ["1", "2", "3", "4", "5", "6", "7", "8", "9"]);
  await page.screenshot({ path: resolve(artifacts, "completion-runtime-intranet-1280.png"), fullPage: true });
  await visit("/function/intranet/?task=missing&tab=sessions");
  await page.getByText("The selected task is not available in this company scope", { exact: true }).waitFor();
  assert.equal(await scope.count(), 0, "an unavailable explicit task never silently selects a different task");
  await page.getByRole("button", { name: "Use the latest task", exact: true }).click();
  await scope.filter({ hasText: "#12" }).waitFor();
  assert.ok(requests.some((row) => row.path === "/sessions" && row.query.task_id === "99"), "task switch scopes Shell session requests to the selected task");
  assert.ok(requests.some((row) => row.path === "/intranet/topology" && row.query.task_id === "99"), "task switch scopes topology requests to the selected task");
  assert.equal(requests.filter((row) => ["/sessions", "/tunnels", "/intranet/topology", "/intranet/credentials"].includes(row.path) && !row.query.task_id).length, 0, "workspace never requests unscoped managed resources");
  records.push("Intranet defaults by creation time, pins task scope, switches scoped requests and handles missing tasks without fallback");
  records.push("Runtime sidebar renders fixture percentages, plotted one-minute history and all nine navigation groups");
  await page.setViewportSize({ width: 360, height: 960 });
  await withinViewport(select, "mobile intranet task selector");
  await withinViewport(scope, "mobile intranet task scope banner");
  await page.screenshot({ path: resolve(artifacts, "completion-intranet-360.png"), fullPage: true });
  await page.setViewportSize({ width: 1280, height: 960 });

  await visit("/system/proxy-pool/");
  await page.getByTestId("proxy-pool-node").filter({ hasText: "Synthetic node A" }).waitFor();
  const enabled = page.getByTestId("proxy-pool-enable");
  const auto = page.getByTestId("proxy-pool-auto");
  const rotate = page.getByTestId("proxy-pool-rotate");
  assert.equal(await enabled.getAttribute("aria-checked"), "false", "managed proxy pool starts disabled");
  assert.equal(await auto.getAttribute("aria-checked"), "false");
  assert.equal(await rotate.count(), 0, "controls for a running pool stay hidden while the pool is off");
  assert.equal(mutations.filter((row) => row.path.startsWith("/proxy-pool")).length, 0, "viewing proxy configuration never starts or configures a process");
  await page.getByTestId("proxy-pool-import-content").fill("http://synthetic-user:synthetic-password@127.0.0.1:19880#Synthetic imported node");
  await clickResponse(page.getByTestId("proxy-pool-import"), "/proxy-pool/import");
  await page.getByTestId("proxy-pool-node").filter({ hasText: "Synthetic imported node" }).waitFor();
  await page.waitForFunction(() => document.querySelector('[data-testid="proxy-pool-import-content"]').value === "");
  assert.equal((await page.locator("body").innerText()).includes("synthetic-password"), false, "imported credentials are not echoed in node/status displays");
  assert.equal(await page.getByTestId("proxy-pool-advanced").getAttribute("open"), null, "advanced configuration starts collapsed");
  await clickResponse(enabled, "/proxy-pool/config", "PUT");
  await page.waitForFunction(() => document.querySelector('[data-testid="proxy-pool-enable"]').getAttribute("aria-checked") === "true");
  assert.deepEqual(changes("/proxy-pool/config")[0].input, { enabled: true }, "the main pool switch takes effect directly");
  await page.getByTestId("proxy-pool-advanced").locator("summary").click();
  await setSwitch(auto, true);
  await page.getByLabel("mihomo executable path", { exact: true }).fill("/synthetic/installed/mihomo");
  assert.equal(changes("/proxy-pool/config").length, 1, "advanced settings remain local until saved");
  await clickResponse(page.getByTestId("proxy-pool-save"), "/proxy-pool/config", "PUT");
  await rotate.click({ trial: true });
  assert.equal(changes("/proxy-pool/config").length, 2);
  assert.equal(Object.hasOwn(changes("/proxy-pool/config")[1].input, "enabled"), false, "saving advanced configuration does not change pool enablement");
  assert.equal(changes("/proxy-pool/config")[1].input.auto, true);
  await clickResponse(page.getByTestId("proxy-pool-check-all"), "/proxy-pool/check", "POST", 202);
  const nodeA = page.getByTestId("proxy-pool-node").filter({ hasText: "Synthetic node A" });
  await clickResponse(nodeA.getByRole("button", { name: "Pin proxy node", exact: true }), "/proxy-pool/control");
  await nodeA.getByRole("button", { name: "Unpin proxy node", exact: true }).waitFor();
  assert.equal(await rotate.isDisabled(), true, "pinning disables manual rotation until explicitly unpinned");
  assert.deepEqual(changes("/proxy-pool/control").at(-1).input, { action: "pin", node_id: "fixture-a" });
  await clickResponse(nodeA.getByRole("button", { name: "Unpin proxy node", exact: true }), "/proxy-pool/control");
  await clickResponse(rotate, "/proxy-pool/control");
  assert.equal(changes("/proxy-pool/control").at(-1).input.action, "rotate");
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 960 });
    await withinViewport(page.getByTestId("proxy-pool-save"), "proxy save action");
    await withinViewport(page.getByTestId("proxy-pool-import-content"), "proxy import field");
    await page.screenshot({ path: resolve(artifacts, `completion-proxy-pool-${width}.png`), fullPage: true });
  }
  records.push("Proxy enablement changes only through the main switch; advanced settings save separately, imported credentials clear, and health/pin/unpin/rotation controls remain explicit");

  await page.setViewportSize({ width: 1280, height: 960 });
  const beforeExpertVisit = mutations.length;
  const originalExpertAgents = structuredClone(expertAgents);
  const originalRepairDependencies = structuredClone(expertTemplates.find((row) => row.key === "payout_analyst").dependencies);
  const readRetainedExpertPrompts = () => page.evaluate(async () => Promise.all(["payout_analyst", "kb_curator"].map(async (key) => {
    const reply = await fetch(`/api/agents/${key}`);
    if (!reply.ok) throw new Error("Synthetic role prompt read failed");
    const { prompt, versions } = await reply.json();
    return { prompt, versions };
  })));
  const retainedExpertPrompts = await readRetainedExpertPrompts();
  await visit("/system/extensions/");
  await page.waitForURL("**/system/agents/");
  await page.getByRole("heading", { name: "Agent", exact: true }).waitFor();
  assert.equal(await page.getByRole("link", { name: "Expert roles and reusable prompts", exact: true }).count(), 0, "the sidebar has only the native Agent management entry");
  assert.equal(await page.getByRole("heading", { name: "Reusable prompt presets", exact: true }).count(), 0, "the retired page cannot apply a second prompt preset");
  assert.equal(requests.filter((row) => row.path.startsWith("/prompt-presets")).length, 0, "native Agent management never fetches the retired preset APIs");
  const readyExpert = page.getByTestId("expert-enabled-kb_curator");
  const unavailableExpert = page.getByTestId("expert-enabled-code_auditor");
  const enabledUnavailableExpert = page.getByTestId("expert-enabled-cloud");
  const repairableExpert = page.getByTestId("expert-enabled-payout_analyst");
  const repairableCard = page.getByTestId("agent-card-payout_analyst");
  await readyExpert.waitFor();
  assert.equal(mutations.length, beforeExpertVisit, "the legacy link redirects to native Agent management without changing role enablement or prompts");
  assert.deepEqual(expertAgents, originalExpertAgents, "GET preserves every installed role's enabled state");
  assert.deepEqual(expertTemplates.find((row) => row.key === "payout_analyst").dependencies, originalRepairDependencies, "GET does not repair missing bindings");
  assert.equal(await readyExpert.getAttribute("aria-checked"), "true");
  assert.equal(await unavailableExpert.getAttribute("aria-checked"), "false");
  assert.equal(await unavailableExpert.isDisabled(), true, "an expert with missing dependencies cannot be enabled");
  assert.equal(await enabledUnavailableExpert.isDisabled(), false, "an enabled expert can always be disabled despite missing dependencies");
  assert.equal(await page.getByTestId("expert-enabled-reverser").count(), 0, "a same-key built-in is never exposed as an expert toggle");
  assert.equal(await page.getByTestId("expert-repair-reverser").count(), 0, "a same-key built-in is never exposed as a repair target");
  await repairableCard.getByRole("button").first().click();
  const agentEditor = page.getByRole("dialog");
  await agentEditor.locator("textarea").first().waitFor();
  await page.waitForFunction(() => document.querySelector('[role="dialog"] textarea')?.value.includes("operator-customized payout prompt"));
  assert.equal(await agentEditor.locator("textarea").first().inputValue(), expertRolePrompts.payout_analyst.prompt, "the native editor shows the active customized prompt rather than the factory template");
  assert.equal(await page.getByText(expertTemplates.find((row) => row.key === "payout_analyst").prompt, { exact: true }).count(), 0, "factory prompt previews no longer compete with the current prompt");
  await page.keyboard.press("Escape");
  await agentEditor.waitFor({ state: "hidden" });
  assert.equal(await repairableExpert.getAttribute("aria-checked"), "false");
  assert.equal(await repairableExpert.isDisabled(), true, "missing tool or skill bindings block enabling");
  await repairableCard.getByText("Tools not bound to role:", { exact: true }).waitFor();
  await repairableCard.getByText("Skills not bound to role:", { exact: true }).waitFor();
  assert.equal(await repairableCard.getByRole("link", { name: "Open tool settings", exact: true }).getAttribute("href"), "/system/tools/");
  assert.equal(await repairableCard.getByRole("link", { name: "Open skill settings", exact: true }).getAttribute("href"), "/system/skills/");
  await clickResponse(page.getByTestId("expert-repair-payout_analyst"), "/expert-templates/payout_analyst/repair");
  await page.waitForFunction(() => !document.querySelector('[data-testid="expert-enabled-payout_analyst"]').disabled);
  await repairableCard.getByText("Dependencies ready", { exact: true }).waitFor();
  assert.equal(await repairableExpert.getAttribute("aria-checked"), "false", "repairing dependencies never enables the role");
  assert.equal(expertAgents.find((row) => row.key === "payout_analyst").enabled, false);
  assert.deepEqual(mutations.slice(beforeExpertVisit).map(({ method, path, input }) => ({ method, path, input })), [{ method: "POST", path: "/expert-templates/payout_analyst/repair", input: {} }], "repair sends only the explicit binding action");
  assert.deepEqual(expertTemplates.find((row) => row.key === "payout_analyst").dependencies, readyDependencies, "repair clears both required binding gaps");
  assert.deepEqual(await readRetainedExpertPrompts(), retainedExpertPrompts, "repair preserves the customized role prompt and an independent existing role's prompt version");
  await clickResponse(repairableExpert, "/expert-templates/payout_analyst/enabled");
  await page.waitForFunction(() => document.querySelector('[data-testid="expert-enabled-payout_analyst"]').getAttribute("aria-checked") === "true");
  assert.deepEqual(changes("/expert-templates/payout_analyst/enabled").map((row) => row.input), [{ enabled: true }], "only a separate switch action enables a repaired role");
  await clickResponse(page.getByTestId("expert-repair-code_auditor"), "/expert-templates/code_auditor/repair");
  await page.getByTestId("expert-repair-code_auditor").click({ trial: true });
  assert.equal(await unavailableExpert.isDisabled(), true, "repair cannot fabricate a missing implementation");
  assert.equal(await unavailableExpert.getAttribute("aria-checked"), "false");
  await page.getByTestId("agent-card-code_auditor").getByText("No callable implementation:", { exact: true }).waitFor();
  assert.equal(changes("/expert-templates/code_auditor/enabled").length, 0);
  records.push("Explicit repair resolves required tool and skill bindings, preserves disabled state and existing prompt versions, permits separate enablement, and leaves missing implementations blocked");
  await clickResponse(enabledUnavailableExpert, "/expert-templates/cloud/enabled");
  await page.waitForFunction(() => document.querySelector('[data-testid="expert-enabled-cloud"]').getAttribute("aria-checked") === "false");
  assert.deepEqual(changes("/expert-templates/cloud/enabled").at(-1).input, { enabled: false });
  await clickResponse(readyExpert, "/expert-templates/kb_curator/enabled");
  await page.waitForFunction(() => document.querySelector('[data-testid="expert-enabled-kb_curator"]').getAttribute("aria-checked") === "false");
  await clickResponse(readyExpert, "/expert-templates/kb_curator/enabled");
  await page.waitForFunction(() => document.querySelector('[data-testid="expert-enabled-kb_curator"]').getAttribute("aria-checked") === "true");
  assert.deepEqual(changes("/expert-templates/kb_curator/enabled").map((row) => row.input), [{ enabled: false }, { enabled: true }]);
  await clickResponse(page.getByTestId("expert-disable-all"), "/expert-templates/disable");
  await page.waitForFunction(() => document.querySelector('[data-testid="expert-disable-all"]').disabled);
  assert.ok(expertAgents.filter((row) => !row.builtin).every((row) => !row.enabled), "disable-all stops every installed custom expert");
  assert.ok(expertAgents.filter((row) => row.builtin).every((row) => row.enabled), "disable-all preserves Worker and same-key built-ins");
  assert.equal(mutations.filter((row) => row.path.startsWith("/prompt-presets")).length, 0, "expert toggles never apply or rewrite prompt presets");
  assert.equal(mutations.filter((row) => row.path.startsWith("/agents")).length, 0, "expert repair and toggles never rewrite native role prompts");
  assert.deepEqual(await readRetainedExpertPrompts(), retainedExpertPrompts, "repair and enable/disable controls retain both original role prompt versions");
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 960 });
    await withinViewport(page.getByTestId("expert-disable-all"), "disable-all expert action");
    await withinViewport(readyExpert, "individual expert enablement switch");
    await withinViewport(page.getByTestId("expert-repair-payout_analyst"), "expert binding repair action");
    await page.screenshot({ path: resolve(artifacts, `completion-experts-${width}.png`), fullPage: true });
  }
  records.push("Legacy expert links redirect to native Agent management; its editor shows the current prompt, and operational controls preserve built-ins and prompts at mobile and desktop widths");

  const beforeAuxiliaryVisits = mutations.length;
  await visit("/system/skills/");
  await page.getByText("Skill full-text search", { exact: true }).first().click();
  await page.getByRole("textbox", { name: "Skill query", exact: true }).fill("evidence");
  await clickResponse(page.getByRole("button", { name: "Search", exact: true }), "/skills/search", "GET");
  await page.getByText("Synthetic indexed skill evidence", { exact: true }).waitFor();
  await visit("/system/cleanup/");
  await clickResponse(page.getByRole("button", { name: "Scan managed residues", exact: true }), "/maintenance/cleanup", "GET");
  await page.getByText("0 cleanup candidates", { exact: false }).waitFor();
  assert.equal(mutations.length, beforeAuxiliaryVisits, "relocated skill search and cleanup scan remain read-only");
  records.push("Skill full-text search and managed cleanup remain reachable in their owning pages after retiring the expert/preset page");

  await page.setViewportSize({ width: 1440, height: 960 });
  await visit("/armor/");
  const armorText = page.getByRole("textbox", { name: "破甲文本", exact: true });
  await armorText.waitFor();
  await page.waitForFunction(() => document.querySelector('[aria-label="破甲文本"]')?.value === "SYNTHETIC-SAVED-ARMOR");
  await page.getByRole("combobox").filter({ hasText: "老魏破甲加强版" }).waitFor();
  await Promise.all([page.waitForResponse((response) => response.url().endsWith("/api/settings") && response.request().method() === "PUT"), setSwitch(page.locator("#armor-enabled"), false)]);
  assert.equal(armorSettings.armor_enabled, false, "master switch is persisted");
  await page.getByRole("combobox").filter({ hasText: "老魏破甲加强版" }).click();
  await clickResponse(page.getByRole("option", { name: "不使用预设（当前文本）", exact: true }), "/settings", "PUT");
  assert.equal(armorSettings.armor_preset_active, "", "deselecting the preset persists its cleared marker");
  assert.equal(armorSettings.armor_prompt, "SYNTHETIC-SAVED-ARMOR", "deselecting keeps the saved policy body");
  await armorText.fill("SYNTHETIC-EDITED-ARMOR");
  await clickResponse(page.getByRole("button", { name: "保存文本", exact: true }), "/settings", "PUT");
  assert.equal(armorSettings.armor_prompt, "SYNTHETIC-EDITED-ARMOR");
  await visit("/armor/");
  await page.waitForFunction(() => document.querySelector('[aria-label="破甲文本"]')?.value === "SYNTHETIC-EDITED-ARMOR");
  await page.getByRole("button", { name: "新建预设", exact: true }).click();
  const armorDialog = page.getByRole("dialog");
  await armorDialog.locator("#armor-preset-name").fill("Synthetic armor preset");
  await armorDialog.locator("#armor-preset-text").fill("SYNTHETIC-PRESET-BODY");
  await clickResponse(armorDialog.getByRole("button", { name: "保存", exact: true }), "/armor/presets", "POST");
  await armorDialog.waitFor({ state: "hidden" });
  assert.equal(armorPresets.length, 2, "creating a preset retains the original preset");
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 960 });
    await withinViewport(page.locator("#armor-enabled"), "armor master switch");
    await withinViewport(armorText, "saved armor policy editor");
    await page.screenshot({ path: resolve(artifacts, `completion-armor-${width}.png`), fullPage: true });
  }
  records.push("Armor page restores the saved legacy preset, persists master/text edits across reloads, retains existing presets on create, and remains accessible at desktop/mobile widths");

  assert.deepEqual(pageErrors, [], "no uncaught browser errors on completion pages");
  assert.equal(mutations.filter((row) => /\/test$|\/tasks\//.test(row.path)).length, 0, "UI checks never send a real notification or start a task");
} catch (error) {
  await page.screenshot({ path: resolve(artifacts, "completion-failure.png"), fullPage: true }).catch(() => {});
  throw error;
} finally {
  await writeFile(resolve(artifacts, "completion-results.json"), JSON.stringify({ records, pageErrors, apiRequests: requests.length, mutations: mutations.map(({ method, path }) => ({ method, path })) }, null, 2) + "\n");
  await browser.close();
  await new Promise((done) => server.close(done));
}
console.log(records.join("\n"));
