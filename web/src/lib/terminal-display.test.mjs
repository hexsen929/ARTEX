import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";

import { localizeKnownIntentTitle, localizeKnownProviderText, localizeTerminalTrace } from "./terminal-display.ts";

const zh = JSON.parse(await readFile(new URL("../i18n/locales/zh-CN.json", import.meta.url), "utf8"));
const translate = (key, vars = {}) =>
  Object.entries(vars).reduce((text, [name, value]) => text.replaceAll(`{${name}}`, String(value)), zh[key] ?? key);

test("model-error trace is localized while its raw provider error remains visible", () => {
  const summary = "(no text summary; terminal state model_error: the model or API call failed)";
  const detail = [
    "- **Terminal state**: `model_error` - the model or API call failed and retries were exhausted",
    '- **Underlying error**: `anthropic: status 403: {"error":{"message":"new_api_error"}}`',
    "- **Executed**: 1 model turns",
    "- **Run duration**: 1.2s",
    "- **Tool calls**: the run ended before any tool call was made",
  ].join("\n");

  const shown = localizeTerminalTrace(summary, detail, true, translate);
  assert.ok(shown?.includes("终止状态：模型/API 调用失败 (model_error)"));
  assert.ok(shown?.includes("模型服务返回 HTTP 403"));
  assert.ok(shown?.includes("anthropic: status 403"), "preserves the raw provider response for debugging");
  assert.ok(shown?.includes("本轮没有调用任何工具。"));
  assert.ok(!shown?.includes("Underlying error"));
});

test("malformed tool arguments do not get described as a barely explored transport failure", () => {
  const summary = "(no text summary; terminal state model_error: a tool call returned incomplete or invalid arguments and was not executed)";
  const error = 'model returned incomplete arguments for tool "record_fact" (truncated JSON); the tool was not run';
  const detail = [
    "- **Terminal state**: `model_error` - a tool call returned incomplete or invalid arguments and was not executed",
    `- **Underlying error**: \`${error}\``,
  ].join("\n");

  const shown = localizeTerminalTrace(summary, detail, true, translate);
  assert.ok(shown?.includes(error));
  assert.ok(!shown?.includes("几乎没有实际探索"));
});

test("provider safety refusal is explained without changing other model output", () => {
  const raw = "This request was declined by the router's safety guard. Please rephrase it.";
  assert.equal(
    localizeKnownProviderText(raw, translate),
    "上游模型路由的安全策略拒绝了这条请求。这不是任务目标范围校验错误；请改写请求或更换模型后再试。",
  );
  assert.equal(localizeKnownProviderText("ordinary model answer", translate), "ordinary model answer");
});

test("intent titles localize only the fixed English goal prefix", () => {
  assert.equal(
    localizeKnownIntentTitle("serves goal #31109: 在直连出口测试接口权限", translate),
    "对应目标 #31109： 在直连出口测试接口权限",
  );
  assert.equal(localizeKnownIntentTitle("人工编写的普通意图标题", translate), "人工编写的普通意图标题");
});

test("timeout diagnostics and run statistics are localized even when the run is exhausted, not an error", () => {
  const summary = [
    "(run budget cap reached (timeout); wrap-up wrote back facts, ran for 31 turns / ",
    "22m35s; no text summary this run)",
  ].join("");
  const detail = [
    "- **Terminal state**: timeout - reached this run's wall-clock budget (MaxDuration):",
    "at the deadline the in-flight tool is interrupted and the run settles in place, writing back",
    "the identified facts and assets; the intent is marked exhausted",
    "- **Executed**: 31 model turns",
    "- **Run duration**: 22m35s",
    "- **Total tokens**: input 3043025 / output 15385 / cache read 0 / cache write 0",
    "- **Last tool before interruption**: insert_assets (returned normally)",
  ].join("\n");

  const shown = localizeTerminalTrace(summary, detail, false, translate);
  assert.ok(shown?.includes("本轮达到运行上限（运行超时）"));
  assert.ok(shown?.includes("本轮已达到运行时限"));
  assert.ok(shown?.includes("模型调用轮数：31"));
  assert.ok(shown?.includes("运行时长：22m35s"));
  assert.ok(shown?.includes("Token 总量：输入 3043025"));
  assert.ok(shown?.includes("中断前最后一个工具：insert_assets（正常返回）"));
  assert.ok(!shown?.includes("run budget cap reached"));
  assert.ok(!shown?.includes("wall-clock budget"));
  assert.ok(!shown?.includes("Last tool before interruption"));
});

test("a normal no-summary completion is localized and does not call its last tool an interruption", () => {
  const summary = "(no text summary; terminal state completed: the model ended this turn normally but left no text summary; facts and assets are as recorded by this turn's tool calls)";
  const detail = [
    "- **Terminal state**: completed - the model ended this turn normally but left no text summary; facts and assets are as recorded by this turn's tool calls",
    "- **Executed**: 10 model turns",
    "- **Run duration**: 4m18s",
    "- **Total tokens**: input 248975 / output 7724 / cache read 234794 / cache write 0",
    "- **Last tool before interruption**: add_intent (returned normally)",
  ].join("\n");

  const shown = localizeTerminalTrace(summary, detail, false, translate);
  assert.ok(shown?.includes("终止状态：正常结束 (completed)"));
  assert.ok(shown?.includes("模型已正常结束本轮"));
  assert.ok(shown?.includes("模型调用轮数：10"));
  assert.ok(shown?.includes("运行时长：4m18s"));
  assert.ok(shown?.includes("Token 总量：输入 248975"));
  assert.ok(shown?.includes("本轮最后调用的工具：add_intent（正常返回）"));
  assert.ok(!shown?.includes("Last tool before interruption"));
  assert.ok(!shown?.includes("no text summary"));
});

test("a provider refusal is localized even when the run itself is not marked as an error", () => {
  const shown = localizeTerminalTrace(
    "(no text summary; provider refusal (stop_reason end_turn): the provider's safety system declined this request)",
    "- **Terminal state**: `completed`, but the provider declined this request.",
    false,
    translate,
  );
  assert.ok(shown?.includes("模型提供方安全策略拒绝"));
  assert.ok(shown?.includes("本轮意图未完成"));
});
