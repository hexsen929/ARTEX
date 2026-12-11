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
