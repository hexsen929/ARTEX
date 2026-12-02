// CI-only browser checks against web/out. All target/session/tunnel responses
// below are synthetic; no real ARTEX process, target or command is started.
import assert from "node:assert/strict";
import { createServer } from "node:http";
import { mkdir, readFile, stat, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { extname, resolve } from "node:path";

const require = createRequire(process.env.ARTEX_UI_PLAYWRIGHT ?? import.meta.url);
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
  localStorage.setItem("artex_token", "synthetic-intranet-fixture");
  localStorage.setItem("artex.locale", "en");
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
let releaseCommand;
let delayCommand = false;
let failNextRead = false;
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
  else if (path === "/intranet/credentials") data = { credentials: [{ id: 8, task_id: Number(query.task_id), domain: "synthetic.example", username: "synthetic-account", password: "sy***", source: "user", note: "Synthetic masked account" }] };
  else if (path === "/intranet/topology") data = { nodes: [{ id: "platform", label: "ARTEX", kind: "platform", ip: "", session_ids: [], status: "alive" }, { id: "host", label: `host-${query.task_id}.example`, kind: "host", ip: "10.20.0.5", session_ids: query.task_id === "12" ? [101] : [202], status: "alive" }], edges: [{ source: "platform", target: "host", kind: "tunnel", tunnel_id: 301, status: "alive" }] };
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
  if (["/sessions", "/tunnels", "/intranet/credentials", "/intranet/topology"].includes(path) || /^\/(sessions|tunnels)\/\d+/.test(path)) {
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
  const row = page.getByTestId("intranet-shell-session").filter({ hasText: "#101" });
  await row.getByRole("button", { name: "Open workbench", exact: true }).click();
  const workbench = page.getByTestId("intranet-session-workbench");
  await workbench.waitFor();
  assert.equal(mutations.length, 0, "opening a Shell workbench is passive");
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
  await page.getByText("sy***", { exact: true }).waitFor();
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
  await writeFile(resolve(artifacts, "intranet-results.json"), JSON.stringify({ errors, unexpected, apiRequests: requests.length, mutations }, null, 2) + "\n");
  await browser.close();
  await new Promise((done) => server.close(done));
}
console.log("Task-scoped Shell workbench, UTF-8 files, tunnel teardown, masked accounts, topology and stale-response isolation passed");
