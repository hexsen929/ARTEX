// CI-only browser checks against web/out. All target/session/tunnel responses
// below are synthetic; no real OpenAI process, target or command is started.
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
    if (path !== root && !path.startsWith(root + "/")) throw new Error("outside export");
    if ((await stat(path)).isDirectory()) path += "/index.html";
    res.writeHead(200, { "Content-Type": mime[extname(path)] ?? "application/octet-stream" });
    res.end(await readFile(path));
  } catch { res.writeHead(404).end(); }
});
await new Promise((done) => server.listen(0, "127.0.0.1", done));
const origin = `http://127.0.0.1:${server.address().port}`;
const browser = await chromium.launch({ headless: true });
const context = await browser.newContext({ timezoneId: "Asia/Shanghai" });
await context.addInitScript(() => {
  localStorage.setItem("openai_token", "synthetic-intranet-fixture");
  localStorage.setItem("openai.locale", "en");
});
await context.route("**/*", (route) => new URL(route.request().url()).origin === origin ? route.continue() : route.abort());
const requests = [];
const mutations = [];
const errors = [];
const unexpected = [];
const now = new Date().toISOString();
const taskRows = [
  { id: "99", name: "Synthetic older task", status: "done", created_at: "2026-11-01T00:00:00Z" },
  { id: "12", name: "Synthetic latest task", status: "paused", created_at: "2026-12-01T00:00:00Z" },
];
const shell = (task, id) => ({ id, kind: "http_shell", host_asset_id: 1, url: `https://host-${task}.example/synthetic.php`, lang: "php", status: "alive", created_by_task: Number(task), last_beat: now, created_at: now });
let sessionRows = [shell("12", 101), shell("12", 102), shell("99", 202), shell("77", 303)];
let tunnels = [{ id: 301, task_id: 12, kind: "socks", adapter: "suo5", listen_host: "127.0.0.1", listen_port: 19900, proxy_address: "socks5://127.0.0.1:19901", credentials_required: true, via_session_id: 101, state: "alive", last_check: now }];
let inventoryRows = [];
const inventorySecret = "synthetic-inventory-value-never-returned";
const handoffs = new Map();
let scopeRows = [{ id: 81, task_id: 12, network: "10.20.0.0/24", sample_ips: ["10.20.0.5"], hits: 1, status: "pending" }];
let releaseCommand;
let delayCommand = false;
let failNextRead = false;
let egressFailed = false;
let sameEgressIP = false;
let delayEgress = false;
let releaseEgress;
await context.route("**/api/**", async (route) => {
  const request = route.request();
  const url = new URL(request.url());
  const path = url.pathname.replace(/^\/api/, "");
  const method = request.method();
  const input = request.postData() ? request.postDataJSON() : undefined;
  const query = Object.fromEntries(url.searchParams);
  requests.push({ path, method, query, input });
  if (method !== "GET") mutations.push({ path, method, query, input });
  let data = {};
  let status = 200;
  if (path === "/health") data = { ok: true, version: "synthetic", isolation: { mode: "degraded" } };
  else if (path === "/sidebar-status") data = { tasks: {}, resources: { status: "unavailable", history: [] } };
  else if (path === "/intercept/pending") data = { pending: [] };
  else if (path === "/companies") data = [{ id: 2, name: "Synthetic second company", asset_count: 1 }];
  else if (path === "/tasks") data = { tasks: query.company === "2" ? [{ id: "77", name: "Synthetic company task", created_at: now, status: "paused" }] : taskRows, active: "" };
  else if (path === "/sessions") data = { sessions: sessionRows.filter((row) => String(row.created_by_task) === query.task_id) };
  else if (path === "/tunnels") data = { tunnels: tunnels.filter((row) => String(row.task_id) === query.task_id) };
  else if (path === "/credential-inventory" && method === "GET") {
    const items = inventoryRows.filter((row) => String(row.task_id) === query.task_id);
    data = { items, total: items.length, limit: 25, offset: Number(query.offset ?? 0) };
  }
  else if (path === "/credential-inventory" && method === "POST") {
    const item = { id: 901, task_id: Number(query.task_id), kind: input.kind, domain: input.domain, username_masked: "sy***", has_secret: true, has_note: !!input.note, source: "manual", source_task_id: Number(query.task_id), verified: false, created_at: now, updated_at: now };
    inventoryRows.push(item); data = item; status = 201;
  }
  else if (path === "/credential-inventory/901/verification" && method === "POST") {
    inventoryRows = inventoryRows.map((item) => item.id === 901 ? { ...item, verified: input.verified } : item);
    data = inventoryRows.find((item) => item.id === 901);
  }
  else if (path === "/credential-inventory/reuse-plan" && method === "POST") {
    const items = inventoryRows.filter((item) => String(item.task_id) === query.task_id && item.domain === input.domain).map((item) => ({ credential_id: item.id, task_id: item.task_id, score: 80, verified: item.verified, reasons: ["exact_explicit_domain", ...(item.verified ? ["operator_marked_verified"] : [])] }));
    data = { items, total_candidates: items.length, truncated: false, actions_taken: 0 };
  }
  else if (/^\/sessions\/\d+\/handoff(?:\/\d+)?$/.test(path)) {
    const [, , sessionID, , targetID] = path.split("/");
    const taskIDs = handoffs.get(sessionID) ?? [];
    if (method === "POST") { handoffs.set(sessionID, [...new Set([...taskIDs, input.task_id])]); data = { authorized: true, target_approval_inherited: false }; }
    else if (method === "DELETE") { handoffs.set(sessionID, taskIDs.filter((id) => id !== Number(targetID))); data = { removed: true }; }
    else data = { session_id: Number(sessionID), owner_task_id: sessionRows.find((row) => row.id === Number(sessionID))?.created_by_task ?? 0, task_ids: taskIDs };
  }
  else if (/^\/tasks\/\d+\/pending-scope$/.test(path)) data = { items: scopeRows.filter((row) => String(row.task_id) === path.split("/")[2]) };
  else if (/^\/tasks\/\d+\/pending-scope\/\d+\/decide$/.test(path)) { scopeRows = scopeRows.filter((row) => String(row.id) !== path.split("/")[4]); data = { ok: true }; }
  else if (/^\/tasks\/\d+\/honeypot-signals$/.test(path)) data = { items: [], unassessed_services: 0, caveat: "Synthetic observations only" };
  else if (path === "/intranet/egress") {
    const taskID = Number(query.task_id);
    const routeSnapshot = { mode: taskID === 99 ? "direct" : "global", address: taskID === 99 ? undefined : "http://proxy.example:8080", capture: false };
    if (method === "POST" && delayEgress) await new Promise((done) => { releaseEgress = done; });
    data = { task_id: taskID, route: routeSnapshot, probe_url: "https://api.ipify.org?format=json" };
    if (method === "POST") {
      data.checked_at = now;
      data.task = egressFailed ? { ok: false, error: "Synthetic task proxy unavailable", error_code: "network" } : { ok: true, ip: sameEgressIP ? "192.0.2.10" : "198.51.100.20" };
      if (input.compare_direct) {
        data.direct = { ok: true, ip: "192.0.2.10" };
        if (!egressFailed) data.same_ip = sameEgressIP;
      }
    }
  }
  else if (path === "/secrets/reveal" && method === "POST") {
    assert.deepEqual(input, { resource: "task_credential", id: "8", task_id: "12", field: "password" });
    data = { value: "SYNTHETIC-VIEWABLE-PASSWORD" };
  }
  else if (path === "/intranet/credentials") data = { credentials: [
    { id: 8, task_id: Number(query.task_id), domain: "synthetic.example", username: "synthetic-account", password: "__masked__", source: "user", note: "Synthetic masked account" },
    { id: 9, task_id: Number(query.task_id), domain: "synthetic.example", username: "synthetic-otp-account", password: "", source: "agent", note: "Synthetic passwordless account" },
  ] };
  else if (path === "/intranet/topology") data = { nodes: [{ id: "platform", label: "OpenAI", kind: "platform", ip: "", session_ids: [], status: "alive" }, { id: "host", label: `host-${query.task_id}.example`, kind: "host", ip: "10.20.0.5", session_ids: query.task_id === "12" ? [101] : [202], status: "alive" }], edges: [{ source: "platform", target: "host", kind: "tunnel", tunnel_id: 301, status: "alive" }] };
  else if (/^\/sessions\/\d+\/exec$/.test(path)) {
    if (delayCommand) await new Promise((done) => { releaseCommand = done; });
    data = { stdout: delayCommand ? "STALE PREVIOUS TASK OUTPUT" : "Synthetic command output", stderr: "" };
  }
  else if (/^\/sessions\/\d+\/read$/.test(path)) {
    if (failNextRead) { failNextRead = false; status = 503; data = { error: "Synthetic read failure" }; }
    else data = { id: 101, path: input.path, content: input.path === "/large.txt" ? "partial" : "Synthetic file content", content_base64: "", truncated: input.path === "/large.txt" };
  }
  else if (/^\/sessions\/\d+\/write$/.test(path)) data = { bytes: Buffer.from(input.content_base64, "base64").length };
  else if (/^\/sessions\/\d+\/probe$/.test(path)) data = { status: "alive" };
  else if (/^\/sessions\/\d+$/.test(path) && method === "DELETE") { sessionRows = sessionRows.map((row) => String(row.id) === path.split("/").at(-1) ? { ...row, status: "dead" } : row); data = { status: "dead" }; }
  else if (path === "/tunnels/301/teardown") { tunnels = tunnels.map((row) => ({ ...row, state: "stopped" })); data = { state: "stopped" }; }
  else if (["/agents", "/settings"].includes(path)) data = {};
  else { unexpected.push({ path, method }); status = 404; data = { error: "Unexpected synthetic API request" }; }
  if (["/sessions", "/tunnels", "/intranet/credentials", "/intranet/topology", "/intranet/egress"].includes(path) || /^\/(sessions|tunnels)\/\d+/.test(path) || path.startsWith("/credential-inventory")) {
    assert.ok(query.task_id, `every managed-resource request is task scoped: ${path}`);
  }
  await route.fulfill({ status, contentType: "application/json", body: JSON.stringify(data) }).catch(() => {});
});
const page = await context.newPage();
page.setDefaultTimeout(15000);
page.on("pageerror", (error) => errors.push(error.message));
async function clickReply(locator, path, method = "POST") {
  const pending = page.waitForResponse((reply) => new URL(reply.url()).pathname === `/api${path}` && reply.request().method() === method);
  await locator.click();
  assert.ok((await pending).ok());
}
async function waitUntil(predicate, message) {
  const until = Date.now() + 5000;
  while (!predicate() && Date.now() < until) await new Promise((done) => setTimeout(done, 25));
  assert.ok(predicate(), message);
}
async function chooseTask(id) {
  await page.locator("#intranet-task").click();
  await page.getByRole("option").filter({ hasText: `#${id}` }).click();
  await page.getByTestId("intranet-task-scope").filter({ hasText: `#${id}` }).waitFor();
}
try {
  await page.setViewportSize({ width: 1280, height: 960 });
  assert.equal((await page.goto(origin + "/function/intranet/")).status(), 200);
  await page.getByTestId("intranet-shell-session").filter({ hasText: "#101" }).waitFor();
  await page.waitForURL((url) => url.searchParams.get("task") === "12");
  assert.equal(mutations.length, 0, "opening the workspace does not execute, probe or deploy anything");
  const egress = page.getByTestId("task-egress");
  await egress.getByText("Global proxy / proxy pool", { exact: true }).waitFor();
  await clickReply(egress.getByRole("button", { name: "Check outbound IP", exact: true }), "/intranet/egress");
  await egress.getByTestId("task-egress-ip").filter({ hasText: "198.51.100.20" }).waitFor();
  assert.equal(mutations.at(-1).input.compare_direct, false, "the default probe does not make a direct comparison request");
  assert.equal((await egress.innerText()).includes("192.0.2.10"), false);
  await egress.getByRole("checkbox").check();
  await clickReply(egress.getByRole("button", { name: "Check outbound IP", exact: true }), "/intranet/egress");
  await egress.getByText("192.0.2.10", { exact: true }).waitFor();
  assert.equal(mutations.at(-1).input.compare_direct, true);
  sameEgressIP = true;
  await clickReply(egress.getByRole("button", { name: "Check outbound IP", exact: true }), "/intranet/egress");
  await egress.getByRole("alert").filter({ hasText: "This alone cannot confirm a proxy bypass" }).waitFor();
  egressFailed = true;
  await clickReply(egress.getByRole("button", { name: "Check outbound IP", exact: true }), "/intranet/egress");
  await egress.getByTestId("task-egress-ip").filter({ hasText: "Synthetic task proxy unavailable" }).waitFor();
  assert.equal((await egress.getByTestId("task-egress-ip").innerText()).includes("192.0.2.10"), false, "a successful direct comparison never replaces a failed task result");
  egressFailed = false; sameEgressIP = false;
  const beforeWorkbench = mutations.length;
  const row = page.getByTestId("intranet-shell-session").filter({ hasText: "#101" });
  await row.getByRole("button", { name: "Open workbench", exact: true }).click();
  const workbench = page.getByTestId("intranet-session-workbench");
  await workbench.waitFor();
  assert.equal(mutations.length, beforeWorkbench, "opening a Shell workbench is passive");
  await workbench.getByLabel("Command", { exact: true }).fill("echo synthetic");
  await clickReply(workbench.getByRole("button", { name: "Execute", exact: true }), "/sessions/101/exec");
  await page.getByTestId("intranet-terminal-output").filter({ hasText: "Synthetic command output" }).waitFor();
  assert.deepEqual(mutations.at(-1).input, { command: "echo synthetic", timeout: 30 });
  assert.equal(mutations.at(-1).query.task_id, "12");
  await workbench.getByRole("tab", { name: "Read and write files", exact: true }).click();
  await workbench.getByLabel("File path", { exact: true }).fill("/synthetic.txt");
  assert.equal(await workbench.getByRole("button", { name: "Write file", exact: true }).isDisabled(), true);
  await clickReply(workbench.getByRole("button", { name: "Read file", exact: true }), "/sessions/101/read");
  await workbench.getByLabel("File content", { exact: true }).fill("合成 fixture");
  page.once("dialog", (dialog) => dialog.accept());
  await clickReply(workbench.getByRole("button", { name: "Write file", exact: true }), "/sessions/101/write");
  assert.equal(Buffer.from(mutations.at(-1).input.content_base64, "base64").toString(), "合成 fixture");
  failNextRead = true;
  const failedRead = page.waitForResponse((reply) => new URL(reply.url()).pathname === "/api/sessions/101/read" && !reply.ok());
  await workbench.getByRole("button", { name: "Read file", exact: true }).click();
  await failedRead;
  assert.equal(await workbench.getByRole("button", { name: "Write file", exact: true }).isDisabled(), true, "a failed refresh cannot write stale file content");
  await workbench.getByLabel("File path", { exact: true }).fill("/large.txt");
  assert.equal(await workbench.getByRole("button", { name: "Write file", exact: true }).isDisabled(), true, "path change invalidates the loaded file");
  await clickReply(workbench.getByRole("button", { name: "Read file", exact: true }), "/sessions/101/read");
  assert.equal(await workbench.getByRole("button", { name: "Write file", exact: true }).isDisabled(), true, "truncated files cannot be written back");
  await page.keyboard.press("Escape");
  await workbench.waitFor({ state: "detached" });
  await page.getByRole("tab", { name: "Tunnels", exact: true }).click();
  await page.getByTestId("intranet-tunnel").filter({ hasText: "socks5://127.0.0.1:19901" }).waitFor();
  assert.equal((await page.getByTestId("intranet-tunnel").innerText()).includes("127.0.0.1:19900"), false, "SOCKS client endpoint is not the server callback listener");
  const teardown = page.getByRole("button", { name: "Tear down", exact: true });
  const count = mutations.length;
  page.once("dialog", (dialog) => dialog.dismiss());
  await teardown.click();
  assert.equal(mutations.length, count, "cancelled teardown never reaches the backend");
  page.once("dialog", (dialog) => dialog.accept());
  await clickReply(teardown, "/tunnels/301/teardown");
  await page.getByRole("tab", { name: "Credentials", exact: true }).click();
  await page.getByText("stored, hidden", { exact: true }).waitFor();
  await page.getByText("No password recorded", { exact: true }).waitFor();
  assert.equal((await page.getByTestId("intranet-managed-resources").innerText()).includes("__masked__"), false, "the API mask sentinel is not displayed as a password");
  assert.equal((await page.getByTestId("intranet-managed-resources").innerText()).includes("SYNTHETIC-VIEWABLE-PASSWORD"), false);
  await clickReply(page.getByRole("button", { name: "View Password", exact: true }), "/secrets/reveal");
  await page.getByText("SYNTHETIC-VIEWABLE-PASSWORD", { exact: true }).waitFor();
  await page.screenshot({ path: resolve(artifacts, "intranet-password-reveal.png") });
  await page.getByRole("button", { name: "Hide Password", exact: true }).click();
  assert.equal(await page.getByText("SYNTHETIC-VIEWABLE-PASSWORD", { exact: true }).count(), 0);
  const inventory = page.getByTestId("credential-inventory");
  const inventoryEditor = page.getByTestId("credential-inventory-editor");
  const inventoryRow = page.getByTestId("credential-inventory-row");
  await inventory.getByRole("button", { name: "Add inventory entry", exact: true }).click();
  await inventoryEditor.getByLabel("Domain", { exact: true }).fill("synthetic.example");
  await inventoryEditor.getByLabel("Username", { exact: true }).fill("synthetic-evidence-user");
  await inventoryEditor.getByLabel("Secret value", { exact: true }).fill(inventorySecret);
  await clickReply(inventoryEditor.getByRole("button", { name: "Save", exact: true }), "/credential-inventory");
  await inventoryEditor.waitFor({ state: "detached" });
  await inventoryRow.filter({ hasText: "#901" }).waitFor();
  assert.equal((await inventory.innerText()).includes(inventorySecret), false, "saved secrets are absent from metadata views");
  assert.equal((await inventory.innerText()).includes("synthetic-evidence-user"), false, "inventory lists expose masked usernames only");
  await clickReply(inventoryRow.getByRole("button", { name: "Mark verified", exact: true }), "/credential-inventory/901/verification");
  await inventoryRow.getByRole("button", { name: "Mark unverified", exact: true }).waitFor();
  await inventory.getByLabel("Explicit target domain", { exact: true }).fill("synthetic.example");
  const beforePlan = mutations.length;
  await clickReply(inventory.getByRole("button", { name: "Build review suggestions", exact: true }), "/credential-inventory/reuse-plan");
  await inventory.getByText(/Exact recorded domain match/).waitFor();
  assert.deepEqual(mutations.slice(beforePlan).map((item) => item.path), ["/credential-inventory/reuse-plan"], "review suggestions never connect to a host or submit a credential");
  await inventory.getByRole("button", { name: "Add inventory entry", exact: true }).click();
  await inventoryEditor.getByLabel("Secret value", { exact: true }).fill("UNSAVED PREVIOUS TASK SECRET");
  delayEgress = true;
  await egress.getByRole("button", { name: "Check outbound IP", exact: true }).click();
  await waitUntil(() => typeof releaseEgress === "function", "old task egress measurement is in flight");
  await chooseTask("99");
  releaseEgress(); delayEgress = false;
  await page.getByTestId("task-egress").getByRole("alert").filter({ hasText: "configured for direct access" }).waitFor();
  assert.equal((await page.getByTestId("task-egress-ip").innerText()).includes("198.51.100.20"), false, "late measurements from another task are discarded");
  assert.equal(await inventoryEditor.count(), 0, "switching task discards an unsaved sensitive form");
  assert.equal(await inventoryRow.count(), 0, "another task never sees the previous inventory");
  await chooseTask("12");
  await inventory.getByRole("button", { name: "Add inventory entry", exact: true }).click();
  assert.equal(await inventoryEditor.getByLabel("Secret value", { exact: true }).inputValue(), "", "returning to a task never restores sensitive drafts");
  await inventoryEditor.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByRole("tab", { name: "Scope review", exact: true }).click();
  const scopeReview = page.getByTestId("recon-scope-suggestions");
  await scopeReview.getByText("10.20.0.0/24", { exact: true }).waitFor();
  const beforeScope = mutations.length;
  page.once("dialog", (dialog) => dialog.accept());
  await clickReply(scopeReview.getByRole("button", { name: "Add to coverage", exact: true }), "/tasks/12/pending-scope/81/decide");
  await scopeReview.getByText(/No pending coverage networks/).waitFor();
  assert.deepEqual(mutations.slice(beforeScope).map((item) => ({ path: item.path, input: item.input })), [{ path: "/tasks/12/pending-scope/81/decide", input: { action: "approve" } }], "coverage approval does not grant target pins or initiate target requests");
  await page.getByRole("tab", { name: "Shell sessions", exact: true }).click();
  await row.getByRole("button", { name: "Session handoff", exact: true }).click();
  const handoff = page.getByRole("dialog", { name: /Session handoff/ });
  await handoff.getByRole("combobox").click();
  await page.getByRole("option").filter({ hasText: "#99" }).click();
  page.once("dialog", (dialog) => dialog.accept());
  await clickReply(handoff.getByRole("button", { name: "Grant access", exact: true }), "/sessions/101/handoff");
  await handoff.getByRole("button", { name: "Revoke access", exact: true }).waitFor();
  assert.deepEqual(mutations.at(-1).input, { task_id: 99 });
  page.once("dialog", (dialog) => dialog.accept());
  await clickReply(handoff.getByRole("button", { name: "Revoke access", exact: true }), "/sessions/101/handoff/99", "DELETE");
  await handoff.getByRole("button", { name: "Revoke access", exact: true }).waitFor({ state: "detached" });
  await page.evaluate(() => { history.pushState(null, "", "/function/intranet/?task=99&tab=sessions"); window.dispatchEvent(new PopStateEvent("popstate")); });
  await page.getByTestId("intranet-task-scope").filter({ hasText: "#99" }).waitFor();
  await handoff.waitFor({ state: "detached" });
  await chooseTask("12");
  await page.getByRole("tab", { name: "Host topology", exact: true }).click();
  await page.getByRole("button", { name: "View host host-12.example", exact: true }).click();
  await page.getByRole("button", { name: "Show all sessions", exact: true }).waitFor();
  assert.equal(await page.getByTestId("intranet-shell-session").filter({ hasText: "#101" }).count(), 1, "selected host keeps its associated session visible");
  assert.equal(await page.getByTestId("intranet-shell-session").filter({ hasText: "#102" }).count(), 0, "selected host hides sessions from other hosts");
  await page.getByRole("button", { name: "Show all sessions", exact: true }).click();
  await page.getByTestId("intranet-shell-session").filter({ hasText: "#102" }).waitFor();
  await chooseTask("99");
  await page.getByTestId("intranet-shell-session").filter({ hasText: "#202" }).waitFor();
  assert.equal(await page.getByTestId("intranet-shell-session").filter({ hasText: "#101" }).count(), 0);
  await page.getByRole("button", { name: "Open workbench", exact: true }).click();
  await workbench.getByLabel("Command", { exact: true }).fill("echo delayed synthetic");
  delayCommand = true;
  await workbench.getByRole("button", { name: "Execute", exact: true }).click();
  await waitUntil(() => typeof releaseCommand === "function", "the old task command is in flight");
  // Simulate browser history changing the scope while an operation is pending.
  await page.evaluate(() => { history.pushState(null, "", "/function/intranet/?task=12"); window.dispatchEvent(new PopStateEvent("popstate")); });
  await page.getByTestId("intranet-task-scope").filter({ hasText: "#12" }).waitFor();
  await workbench.waitFor({ state: "detached" });
  releaseCommand();
  await page.getByTestId("intranet-shell-session").filter({ hasText: "#101" }).waitFor();
  await page.getByTestId("intranet-shell-session").filter({ hasText: "#101" }).getByRole("button", { name: "Open workbench", exact: true }).click();
  assert.equal((await workbench.innerText()).includes("STALE PREVIOUS TASK OUTPUT"), false, "a late result from another task cannot populate this workbench");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Switch company", exact: true }).click();
  await page.getByRole("option").filter({ hasText: "Synthetic second company" }).click();
  await page.getByTestId("intranet-task-scope").filter({ hasText: "#77" }).waitFor();
  await page.getByTestId("intranet-shell-session").filter({ hasText: "#303" }).waitFor();
  assert.equal(await workbench.count(), 0);
  const companyRequests = requests.filter((request) => request.query.task_id === "77");
  assert.ok(companyRequests.length >= 4);
  assert.ok(companyRequests.every((request) => request.query.company_id === "2"), "company and task are sent together after company switch");
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 960 });
    const selector = await page.locator("#intranet-task").boundingBox();
    assert.ok(selector && selector.x >= 0 && selector.x + selector.width <= width + 1, "task selector stays within viewport");
    await page.screenshot({ path: resolve(artifacts, `intranet-managed-${width}.png`), fullPage: true });
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(unexpected, []);
} catch (error) {
  await page.screenshot({ path: resolve(artifacts, "intranet-managed-failure.png"), fullPage: true }).catch(() => {});
  throw error;
} finally {
  if (releaseCommand) releaseCommand();
  if (releaseEgress) releaseEgress();
  await writeFile(resolve(artifacts, "intranet-results.json"), JSON.stringify({ errors, unexpected, apiRequests: requests.length, mutations }, null, 2) + "\n");
  await browser.close();
  await new Promise((done) => server.close(done));
}
console.log("Task-scoped Shell workbench, UTF-8 files, tunnel teardown, masked accounts, credential inventory, handoff, coverage review, topology and stale-response isolation passed");
