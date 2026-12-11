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
const context = await browser.newContext({ timezoneId: "Asia/Shanghai", viewport: { width: 1280, height: 960 } });
await context.addInitScript(() => {
  localStorage.setItem("openai_token", "synthetic-role-llm-fixture");
  localStorage.setItem("openai.locale", "zh-CN");
});
await context.route("**/*", (route) => new URL(route.request().url()).origin === origin ? route.continue() : route.abort());
const dictionary = JSON.parse(await readFile(resolve("src/i18n/locales/zh-CN.json"), "utf8"));
const tr = (key) => dictionary[key] ?? key;
const profiles = [1, 2, 3].map((id) => ({ id: String(id), name: `Synthetic profile ${id}`, model: `model-${id}`, format: "openai" }));
let task = { id: "12", name: "Synthetic task role settings", description: "Synthetic fixture", goal: "Synthetic goal", status: "done", paused: false, created_at: "2026-12-01T00:00:00Z", llm_profile_ids: [1, 2], active_llm_profile_id: 1, llm_rotate: true, llm_failover_state: "ready", agent_llm_profiles: { mainagent: 3 } };
const agents = [
  {
    "id": "1",
    "key": "goals",
    "name": "Goal Decomposer",
    "description": "Breaks a penetration testing task's goal into several independent, verifiable sub-goals.",
    "role": "goals",
    "builtin": true,
    "enabled": true,
    "llm_profile_id": null
  },
  {
    "id": "2",
    "key": "planner",
    "name": "Planner",
    "description": "Reads the posture, judges goals, and only adds exploration intents when there is a genuinely uncovered new direction (one planning loop per task).",
    "role": "planner",
    "builtin": true,
    "enabled": true,
    "llm_profile_id": null
  },
  {
    "id": "3",
    "key": "mainagent",
    "name": "Main",
    "description": "Human-machine interface: observes progress and turns human intent into hints or high-priority intents.",
    "role": "mainagent",
    "builtin": true,
    "enabled": true,
    "llm_profile_id": null
  },
  {
    "id": "4",
    "key": "worker",
    "name": "Worker",
    "description": "Picks up one intent and executes it, writes discovered facts/vulnerabilities back to the knowledge graph, then stops.",
    "role": "worker",
    "builtin": true,
    "enabled": true,
    "llm_profile_id": 3
  },
  {
    "id": "5",
    "key": "auto",
    "name": "Auto",
    "description": "Platform operations assistant: manages tasks (create/view/pause/hint) and assets with tools, and can create/modify skills, custom tools, and MCP.",
    "role": "auto",
    "builtin": true,
    "enabled": true,
    "llm_profile_id": null
  },
  {
    "id": "6",
    "key": "pentest",
    "name": "Penetration Testing",
    "description": "Solo pentest agent: single-handedly walks the full chain from recon → attack surface → deep exploitation → verification → wrap-up, with its own planning, execution, and adversarial verification.",
    "role": "pentest",
    "builtin": true,
    "enabled": true,
    "llm_profile_id": null
  },
  {
    "id": "20",
    "key": "custom",
    "name": "Operator customized name",
    "description": "Operator customized description",
    "role": "assistant",
    "builtin": false,
    "enabled": true
  }
];
const originalAgents = structuredClone(agents);
const mutations = [];
let createTaskBody;
let rejectTaskCreation = false;
let taskCreationFailure = "goal names no target: include the URL/host/IP/path under test (or the literal marker [targetless] for target-less analysis tasks) so workers cannot be dispatched against an unrelated asset";
let resolutionFails = false;
function resolveRole(key) {
  const override = task.agent_llm_profiles?.[key];
  const bound = agents.find((agent) => agent.key === key)?.llm_profile_id;
  const id = override > 0 ? override : override == null && bound ? bound : task.active_llm_profile_id ?? 1;
  const profile = profiles.find((item) => Number(item.id) === id);
  const source = override > 0 ? "task_role" : override == null && bound ? "agent_binding" : task.llm_profile_ids.length ? "task_chain" : "global_profile";
  return { profile_id: id, name: profile.name, model: profile.model, format: profile.format, source, available: true };
}
await context.route("**/api/**", async (route) => {
  const request = route.request();
  const path = new URL(request.url()).pathname.replace(/^\/api/, "");
  const method = request.method();
  if (method !== "GET") mutations.push({ path, method, body: request.postDataJSON() });
  let data = {};
  if (path === "/health") data = { ok: true, version: "2.4.34-synthetic", isolation: { mode: "degraded", reason: "Synthetic fixture" } };
  else if (path === "/tasks" && method === "POST") {
    createTaskBody = request.postDataJSON();
    if (rejectTaskCreation) {
      return route.fulfill({ status: 400, contentType: "application/json", body: JSON.stringify({ error: taskCreationFailure }) });
    }
    data = { ...task, id: "13", name: createTaskBody.name, description: createTaskBody.description, goal: createTaskBody.goal, agent_llm_profiles: createTaskBody.agent_llm_profiles };
  }
  else if (path === "/tasks") data = { tasks: [task], active: "" };
  else if (path === "/tasks/12") data = task;
  else if (path === "/tasks/12/llm/resolution") {
    if (resolutionFails) return route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "Synthetic unavailable resolution" }) });
    data = Object.fromEntries(["worker", "planner", "mainagent"].map((key) => [key, resolveRole(key)]));
  }
  else if (path === "/tasks/12/llm" && method === "PUT") {
    task = { ...task, ...request.postDataJSON() };
    data = { ...task, reopened_intents: 0 };
  }
  else if (path === "/llm/profiles") data = { profiles };
  else if (path === "/agents") data = { agents };
  else if (/^\/agents\//.test(path)) data = { agent: agents.find((a) => a.key === path.split("/")[2]), prompt: "Synthetic retained prompt", versions: [], variables: [], visibility: { mcp: [], skill: [] }, llm_profiles: profiles };
  else if (path === "/expert-templates") data = { items: [] };
  else if (path === "/skills") data = { skills: [] };
  else if (path === "/tools") data = { tools: [] };
  else if (path === "/mcp") data = { servers: [] };
  else if (path === "/companies" || path.includes("/intercept") || path === "/tasks/12/credentials") data = [];
  else if (path === "/stats") data = { tasks: 1, nodes: 0, edges: 0, anchors: 0, goals_total: 0, goals_met: 0 };
  if (request.headers().accept?.includes("text/event-stream")) return route.fulfill({ status: 200, contentType: "text/event-stream", body: ": fixture\n\n" });
  return route.fulfill({ status: path === "/tasks" && method === "POST" ? 201 : 200, contentType: "application/json", body: JSON.stringify(data) });
});
const page = await context.newPage();
page.setDefaultTimeout(15_000);
const errors = [];
page.on("pageerror", (error) => errors.push(error.message));
const openModels = async () => {
  await page.getByRole("button", { name: tr("View or switch the task LLM config"), exact: true }).click();
  await page.getByText(tr("Models for this task"), { exact: true }).waitFor();
};
const choose = async (key, name) => {
  await page.locator(`#task-agent-llm-${key}`).click();
  await page.getByRole("option", { name, exact: true }).click();
};
try {
  await page.goto(origin + "/system/agents/");
  for (const [key, label] of Object.entries({ goals: "目标拆解器", planner: "规划器", worker: "执行器", mainagent: "主智能体", auto: "自动", pentest: "渗透测试" })) {
    await page.getByTestId(`agent-card-${key}`).getByText(label, { exact: true }).waitFor();
  }
  await page.getByText("人机交互入口：观察进度，将用户意图转化为提示或高优先级执行意图。", { exact: true }).waitFor();
  await page.getByText("Operator customized name", { exact: true }).waitFor();
  await page.getByText("Operator customized description", { exact: true }).waitFor();
  assert.equal(mutations.length, 0, "translated cards never rewrite persisted data");
  await page.screenshot({ path: resolve(artifacts, "role-llm-agents-zh.png"), fullPage: true });
  await page.goto(origin + "/function/tasks/detail/?id=12&tab=credentials");
  await openModels();
  await page.getByTestId("task-effective-model-worker").getByText("model-3", { exact: true }).waitFor();
  await page.getByTestId("task-effective-model-planner").getByText("model-1", { exact: true }).waitFor();
  assert.equal(await page.locator("#task-agent-llm-mainagent").innerText(), "Synthetic profile 3 · model-3");
  await choose("worker", "Synthetic profile 2 · model-2");
  await choose("planner", tr("Use task LLM chain"));
  await choose("mainagent", "Synthetic profile 1 · model-1");
  assert.ok((await page.getByTestId("task-effective-model-worker").innerText()).includes("model-3"), "unsaved edits never masquerade as effective selections");
  const saved = page.waitForResponse((r) => r.url().endsWith("/api/tasks/12/llm") && r.request().method() === "PUT");
  await page.getByRole("button", { name: tr("Save"), exact: true }).click();
  await saved;
  assert.deepEqual(mutations.at(-1).body.agent_llm_profiles, { worker: 2, planner: 0, mainagent: 1 });
  assert.deepEqual(agents, originalAgents, "task changes preserve global Agent bindings");
  await page.reload();
  await openModels();
  await page.getByTestId("task-effective-model-worker").getByText("model-2", { exact: true }).waitFor();
  assert.equal(await page.locator("#task-agent-llm-worker").innerText(), "Synthetic profile 2 · model-2");
  await choose("worker", tr("Use task LLM chain"));
  await page.getByText(tr("Worker uses a fixed model, which overrides rotation. Select Use task LLM chain for Worker in this task to use these profiles."), { exact: true }).waitFor({ state: "hidden" });
  // Cancel must discard the draft, including the explicit chain override.
  await page.getByRole("button", { name: tr("Close"), exact: true }).click();
  await openModels();
  assert.equal(await page.locator("#task-agent-llm-worker").innerText(), "Synthetic profile 2 · model-2");
  for (const width of [360, 1280]) {
    await page.setViewportSize({ width, height: 960 });
    for (const key of ["worker", "planner", "mainagent"]) {
      // Radix repositions the open popover asynchronously after a resize.
      const control = page.locator(`#task-agent-llm-${key}`);
      await control.scrollIntoViewIfNeeded();
      let box;
      const deadline = Date.now() + 5000;
      do {
        box = await control.boundingBox();
        if (box && box.width > 0 && box.x >= -1 && box.x + box.width <= width + 1) break;
        await new Promise((done) => setTimeout(done, 25));
      } while (Date.now() < deadline);
      assert.ok(box && box.width > 0 && box.x >= -1 && box.x + box.width <= width + 1, `${key} fits ${width}px: ${JSON.stringify(box)}`);
    }
    const saveControl = page.getByRole("button", { name: tr("Save"), exact: true });
    await saveControl.scrollIntoViewIfNeeded();
    const saveBox = await saveControl.boundingBox();
    assert.ok(saveBox && saveBox.y >= 0 && saveBox.y + saveBox.height <= 960, "Save is reachable by scrolling the panel");
    if (width === 360) {
      await choose("mainagent", tr("Follow Agent settings"));
      await choose("mainagent", "Synthetic profile 1 · model-1");
    }
    await page.screenshot({ path: resolve(artifacts, `role-llm-task-${width}.png`), fullPage: true });
  }
  await choose("worker", tr("Follow Agent settings"));
  await choose("planner", tr("Follow Agent settings"));
  await choose("mainagent", tr("Follow Agent settings"));
  const reset = page.waitForResponse((r) => r.url().endsWith("/api/tasks/12/llm") && r.request().method() === "PUT");
  await page.getByRole("button", { name: tr("Save"), exact: true }).click();
  await reset;
  assert.deepEqual(mutations.at(-1).body.agent_llm_profiles, {});
  assert.equal(mutations.length, 2, "only explicit save actions write");
  // Empty common chain plus fixed role models must not label the whole task
  // as following a default model. The saved server resolution remains visible.
  task = { ...task, llm_profile_ids: [], active_llm_profile_id: undefined, llm_rotate: false, agent_llm_profiles: { worker: 2, planner: 3, mainagent: 1 } };
  await page.reload();
  const modelsButton = page.getByRole("button", { name: tr("View or switch the task LLM config"), exact: true });
  assert.ok((await modelsButton.innerText()).includes(tr("Task models")));
  await openModels();
  await page.getByTestId("task-effective-model-planner").getByText("model-3", { exact: true }).waitFor();
  await page.getByText(tr("Changing models does not rerun exhausted or paused intents."), { exact: true }).waitFor();
  await page.screenshot({ path: resolve(artifacts, "role-llm-effective-models.png"), fullPage: true });
  resolutionFails = true;
  await page.reload();
  await openModels();
  await page.getByText(tr("Could not load effective models"), { exact: true }).waitFor();
  assert.equal(await page.getByTestId("task-effective-model-planner").count(), 0, "failed resolution does not show stale selections");
  assert.equal(mutations.length, 2, "viewing effective models is read-only");
  await page.goto(origin + "/function/tasks/");
  await page.getByRole("button", { name: tr("New task"), exact: true }).click();
  await page.getByLabel(tr("Description"), { exact: true }).fill("Synthetic task with a dedicated Worker model");
  await page.getByLabel(tr("Goal"), { exact: true }).fill("Verify the synthetic creation form saves the selected Worker model.");
  await choose("worker", "Synthetic profile 2 · model-2");
  const created = page.waitForResponse((r) => r.url().endsWith("/api/tasks") && r.request().method() === "POST");
  await page.getByRole("button", { name: tr("Create"), exact: true }).click();
  await created;
  assert.deepEqual(createTaskBody.agent_llm_profiles, { worker: 2 }, "new task sends the chosen role model in the creation request");
  await page.getByText(tr("Task created"), { exact: true }).waitFor();
  rejectTaskCreation = true;
  await page.getByRole("button", { name: tr("New task"), exact: true }).click();
  await page.getByLabel(tr("Description"), { exact: true }).fill("Synthetic targetless validation error translation");
  await page.getByLabel(tr("Goal"), { exact: true }).fill("A sufficiently long synthetic goal without a target.");
  const rejected = page.waitForResponse((r) => r.url().endsWith("/api/tasks") && r.request().method() === "POST");
  await page.getByRole("button", { name: tr("Create"), exact: true }).click();
  await rejected;
  await page.getByText("创建失败：任务名称、描述和目标中都未找到测试对象。请填写待测 URL、主机、IP 或路径；纯分析任务请加 [targetless]。", { exact: true }).waitFor();
  taskCreationFailure = "task goal is too short (minimum 80 characters): name the target and success condition in the task name, description, or goal, or add [targetless] for target-less analysis";
  const shortGoal = page.waitForResponse((r) => r.url().endsWith("/api/tasks") && r.request().method() === "POST");
  await page.getByRole("button", { name: tr("Create"), exact: true }).click();
  await shortGoal;
  await page.getByText("创建失败：任务目标过短（至少 80 个字符）。请在任务名称、描述或目标中写明测试对象和成功判据；纯分析任务请加 [targetless]。", { exact: true }).waitFor();
  assert.deepEqual(errors, []);
  await writeFile(resolve(artifacts, "role-llm-verification.json"), JSON.stringify({ passed: true, checks: ["Chinese built-in labels and descriptions", "custom text preserved", "independent task role model save and reload", "new task sends the selected Worker profile at creation", "task-create target validation errors are translated", "Agent binding isolation", "task chain bypass and rotation warning", "cancel discards draft", "reset to Agent defaults", "360px and desktop layout", "saved effective role models with empty common chain", "unsaved draft isolation", "resolution failure clears stale models", "viewing resolution performs no writes"], create_task_body: createTaskBody, mutations, page_errors: errors }, null, 2));
} finally {
  await context.close();
  await browser.close();
  await new Promise((done) => server.close(done));
}
