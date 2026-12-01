import assert from "node:assert/strict";
import test from "node:test";

import { isSidebarStatus, resourceChartPoints, resourcePercentLabel } from "./runtime-status.ts";
import { latestWorkspaceTask, resolveWorkspaceTask } from "./intranet-workspace.ts";

test("resource charts preserve unknown gaps and retain only real last-minute samples", () => {
  const now = Date.parse("2026-12-02T03:04:05Z");
  const point = (offset, cpu) => ({ at: new Date(now + offset).toISOString(), cpu_percent: cpu, memory_percent: 40, disk_percent: 70 });
  const rows = resourceChartPoints([point(-5000, null), point(-65000, 90), point(-10000, 20), point(10000, 50), { at: "invalid" }], now);
  assert.equal(rows.length, 2);
  assert.equal(rows[0].cpu_percent, 20);
  assert.equal(rows[1].cpu_percent, null);
  assert.equal(resourcePercentLabel(null), "—");
  assert.equal(resourcePercentLabel(Number.NaN), "—");
  assert.equal(resourcePercentLabel(100.1), "100.0%");
});

test("workspace default is the newest task even when an older task is pinned first", () => {
  const tasks = [
    { id: "9", created_at: "2026-11-01T01:00:00Z", pinned: true },
    { id: "12", created_at: "2026-12-02T01:00:00Z" },
    { id: "11", created_at: "2026-12-01T01:00:00Z" },
  ];
  assert.equal(latestWorkspaceTask(tasks)?.id, "12");
  assert.equal(resolveWorkspaceTask(tasks, "")?.id, "12");
  assert.equal(resolveWorkspaceTask(tasks, "9")?.id, "9");
  assert.equal(resolveWorkspaceTask(tasks, "missing"), undefined);
  assert.equal(latestWorkspaceTask([]), undefined);
  assert.equal(tasks[0].id, "9", "selection must not mutate the API's list");
});

test("workspace latest selection has a deterministic same-time tiebreaker", () => {
  const tasks = [{ id: "9", created_unix: 100, created_at: "" }, { id: "10", created_unix: 100, created_at: "" }];
  assert.equal(latestWorkspaceTask(tasks)?.id, "10");
});

test("missing runtime endpoint payloads degrade without corrupting sidebar state", () => {
  assert.equal(isSidebarStatus({}), false);
  assert.equal(isSidebarStatus(null), false);
  assert.equal(isSidebarStatus({ tasks: {}, resources: { history: [] } }), false);
  assert.equal(isSidebarStatus({ tasks: { total: 1, running: 1, queued: 0, paused: 0, terminal: 0 }, resources: { status: "warming_up", history: [] } }), true);
});
