"use client";

import * as React from "react";
import { toast } from "sonner";
import { Loader2Icon, SwordIcon } from "lucide-react";

import { api } from "@/lib/api";
import type { ArmorPreset, ArmorStatus, ArmorRefusalSample } from "@/lib/types";
import { ArmorRules } from "@/components/armor-rules";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";

// 破甲模式独立面板。
//
// 原来这块嵌在【系统配置】页里，混在代理、并发、工作目录那一堆参数中间，
// 看不出它是「四层防线」的一整套机制。抽成独立页面后：
//   · 三层防线的实时计数、规则改写预览、拒答样本回看都在同一屏
//   · 出问题（放弃 > 0）时能立刻看到原文和命中词，照着补规则
//
// 组件自包含：自己拉 settings / presets / status，不依赖外层页面状态。

export function ArmorPanel() {
  const [loaded, setLoaded] = React.useState(false);

  // 开关与文本
  const [enabled, setEnabled] = React.useState(false);
  const [promptInput, setPromptInput] = React.useState("");
  const [presetActive, setPresetActive] = React.useState("");
  const [savingToggle, setSavingToggle] = React.useState(false);
  const [savingText, setSavingText] = React.useState(false);

  // 预设
  const [presets, setPresets] = React.useState<ArmorPreset[]>([]);
  const [savingPreset, setSavingPreset] = React.useState(false);
  const [editorOpen, setEditorOpen] = React.useState(false);
  const [manageOpen, setManageOpen] = React.useState(false);
  const [editId, setEditId] = React.useState<number | null>(null);
  const [presetName, setPresetName] = React.useState("");
  const [presetText, setPresetText] = React.useState("");
  const [presetSaving, setPresetSaving] = React.useState(false);

  // 三层防线状态
  const [stat, setStat] = React.useState<ArmorStatus | null>(null);
  const [samples, setSamples] = React.useState<ArmorRefusalSample[]>([]);
  const [sampleToday, setSampleToday] = React.useState(0);
  const [sampleOpen, setSampleOpen] = React.useState(false);

  // 改写预览
  const [previewIn, setPreviewIn] = React.useState("");
  const [previewOut, setPreviewOut] = React.useState<string | null>(null);

  // AI 改写：三份对照（原文 / 词表 / AI）
  const [aiBusy, setAiBusy] = React.useState(false);
  const [aiResult, setAiResult] = React.useState<{
    input: string;
    lexed: string;
    output: string;
  } | null>(null);
  const [aiErr, setAiErr] = React.useState<string | null>(null);

  // 兜底模型（本地无反审查）
  const [fallbackId, setFallbackId] = React.useState(0);
  const [profiles, setProfiles] = React.useState<{ id: string; name: string; model: string }[]>([]);
  const [savingFallback, setSavingFallback] = React.useState(false);

  // AI 规则提炼
  const [proposeBusy, setProposeBusy] = React.useState(false);
  const [proposed, setProposed] = React.useState<
    { from: string; to: string; note: string }[]
  >([]);
  const [proposeErr, setProposeErr] = React.useState<string | null>(null);

  const loadPresets = React.useCallback(() => {
    api.armorPresets().then(setPresets).catch(() => undefined);
  }, []);

  React.useEffect(() => {
    api
      .settings()
      .then((s) => {
        setEnabled(!!s.armor_enabled);
        setPromptInput(s.armor_prompt ?? "");
        setPresetActive(s.armor_preset_active ?? "");
      })
      .catch(() => undefined)
      .finally(() => setLoaded(true));
    loadPresets();
  }, [loadPresets]);

  // 状态轮询：拒答计数是内存计数（重启归零），20s 一次够用。
  React.useEffect(() => {
    let live = true;
    const load = () => {
      api
        .armorStatus()
        .then((s) => {
          if (live) setStat(s);
        })
        .catch(() => undefined);
    };
    load();
    const t = setInterval(load, 20000);
    return () => {
      live = false;
      clearInterval(t);
    };
  }, []);

  React.useEffect(() => {
    api
      .armorFallback()
      .then((r) => setFallbackId(r.profile_id || 0))
      .catch(() => undefined);
    api
      .llmProfiles()
      .then((list) => setProfiles(list || []))
      .catch(() => undefined);
  }, []);

  const changeFallback = (v: string) => {
    const id = Number(v);
    setSavingFallback(true);
    api
      .setArmorFallback(id)
      .then(() => {
        setFallbackId(id);
        toast.success(id > 0 ? "兜底模型已挂载" : "已关闭兜底模型");
      })
      .catch(() => toast.error("保存失败"))
      .finally(() => setSavingFallback(false));
  };

  const loadSamples = React.useCallback(() => {
    api
      .armorRefusalSamples(50)
      .then((r) => {
        setSamples(r.samples || []);
        setSampleToday(r.today || 0);
      })
      .catch(() => undefined);
  }, []);

  const runPreview = React.useCallback(() => {
    const t = previewIn.trim();
    if (!t) {
      setPreviewOut(null);
      return;
    }
    api
      .armorNormalize(t)
      .then((r) => setPreviewOut(r.output))
      .catch(() => setPreviewOut(null));
  }, [previewIn]);

  const runAI = React.useCallback(() => {
    const t = previewIn.trim();
    if (!t) return;
    setAiBusy(true);
    setAiErr(null);
    setAiResult(null);
    api
      .armorAIRewrite(t)
      .then((r) => setAiResult(r))
      .catch((e) => setAiErr(String(e?.message ?? e)))
      .finally(() => setAiBusy(false));
  }, [previewIn]);

  const runPropose = React.useCallback(
    (apply: boolean) => {
      setProposeBusy(true);
      setProposeErr(null);
      api
        .armorAIProposeRules({ limit: 10, apply })
        .then((r) => {
          setProposed(r.rules || []);
          if (apply && r.applied > 0) {
            toast.success(`已写入 ${r.applied} 条规则并生效`);
            setStat((prev) =>
              prev ? { ...prev, extra_rules: (prev.extra_rules ?? 0) + r.applied } : prev,
            );
          } else if (!r.rules?.length) {
            setProposeErr(
              r.raw_reply
                ? "模型没按格式输出，原始回复：" + r.raw_reply.slice(0, 300)
                : "没提炼出可用规则 —— 可能样本里没有明显触发词",
            );
          }
        })
        .catch((e) => setProposeErr(String(e?.message ?? e)))
        .finally(() => setProposeBusy(false));
    },
    [],
  );

  const toggleEnabled = (v: boolean) => {
    const prev = enabled;
    setEnabled(v);
    setSavingToggle(true);
    api
      .setSettings({ armor_enabled: v })
      .then(() => {
        toast.success(
          v
            ? "已打开破甲总开关（按各智能体的破甲开关生效）"
            : "已关闭破甲总开关",
        );
      })
      .catch(() => {
        setEnabled(prev);
        toast.error("保存失败");
      })
      .finally(() => setSavingToggle(false));
  };

  const savePrompt = () => {
    setSavingText(true);
    api
      .setSettings({ armor_prompt: promptInput })
      .then(() => {
        toast.success(
          promptInput.trim()
            ? "破甲文本已保存（对之后开始的运行生效）"
            : "破甲文本已清空（= 不注入）",
        );
      })
      .catch(() => toast.error("保存失败"))
      .finally(() => setSavingText(false));
  };

  const selectPreset = (v: string) => {
    if (v === "none") {
      setPresetActive("");
      setSavingPreset(true);
      api
        .setSettings({ armor_preset_active: "" })
        .catch(() => toast.error("切换失败"))
        .finally(() => setSavingPreset(false));
      return;
    }
    setSavingPreset(true);
    api
      .applyArmorPreset(Number(v))
      .then((r) => {
        setPresetActive(String(r.armor_preset_active));
        setPromptInput(r.armor_prompt);
        toast.success(`已应用预设「${r.name}」（对之后开始的运行生效）`);
      })
      .catch(() => toast.error("应用预设失败"))
      .finally(() => setSavingPreset(false));
  };

  const openCreate = () => {
    setEditId(null);
    setPresetName(`预设 ${presets.length + 1}`);
    setPresetText(promptInput);
    setEditorOpen(true);
  };

  const openEdit = (p: ArmorPreset) => {
    setEditId(p.id);
    setPresetName(p.name);
    setPresetText(p.text ?? "");
    setEditorOpen(true);
    // 列表不带正文，单条拉一次
    api
      .armorPreset(p.id)
      .then((full) => {
        if (full.text != null) setPresetText(full.text);
      })
      .catch(() => undefined);
  };

  const confirmSave = () => {
    if (!presetName.trim() || !presetText.trim()) return;
    setPresetSaving(true);
    const req =
      editId != null
        ? api.updateArmorPreset(editId, presetName.trim(), presetText)
        : api.saveArmorPreset(presetName.trim(), presetText);
    req
      .then(() => {
        toast.success(editId != null ? "预设已更新" : "预设已保存");
        setEditorOpen(false);
        loadPresets();
      })
      .catch(() => toast.error("保存预设失败"))
      .finally(() => setPresetSaving(false));
  };

  const removePreset = (p: ArmorPreset) => {
    api
      .deleteArmorPreset(p.id)
      .then(() => {
        toast.success(`已删除预设「${p.name}」`);
        if (presetActive === String(p.id)) setPresetActive("");
        loadPresets();
      })
      .catch(() => toast.error("删除失败"));
  };

  return (
    <div className="grid gap-4">
      <Card className="min-w-0">
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <SwordIcon className="size-4" />
            破甲模式
          </CardTitle>
          <CardDescription className="text-[13px] leading-relaxed">
            总开关控制词表改写与拒答重试；系统提示还需打开对应智能体的破甲开关。
            <br />
            <b>① 词表改写</b> —— 使用 {stat?.total_rules ?? "—"} 条当前生效规则，
            在发出去之前换成同义的中性描述，任务详情和日志里仍是原文。
            <br />
            <b>② 拒答重试</b> —— 扣住回复前 400 字嗅探，一旦发现模型开始拒答，
            最多重试 4 次；重试期间缓冲拒答文本，恢复正常输出后再显示。
            <br />
            <b>③ 样本落库</b> —— 重试用尽仍拒答时，把原话和命中词存下来，
            照着补进词表，下次第一层就挡住。
            <br />
            <b>④ 测试策略</b>（本页配置）—— 在执行面 Agent 的系统提示
            末尾追加下方保存的文本。<b>总开关、智能体的破甲开关均打开且文本非空时生效</b>。
            <br />
            planner 不注入 —— 它是规划决策，注入"照做"倾向会污染判断。
            审批闸与授权范围约束不受影响（引擎层拦截）。
          </CardDescription>
        </CardHeader>

        <CardContent className="grid gap-4">
          {/* ── 三层防线实时状态 ── */}
          <div className="rounded-md border border-border/60 bg-muted/30 p-3 text-[12px]">
            <div className="mb-2 flex flex-wrap items-center gap-x-5 gap-y-1">
              <span className="text-muted-foreground">
                词表{" "}
                <b className="text-foreground">{stat?.total_rules ?? "—"}</b> 条
                {stat && stat.extra_rules > 0
                  ? `（内置 ${stat.builtin_rules} + 扩展 ${stat.extra_rules}）`
                  : ""}
              </span>
              <span className="text-muted-foreground">
                嗅到拒答{" "}
                <b className="text-foreground">{stat?.detected ?? 0}</b>
              </span>
              <span className="text-muted-foreground">
                救回{" "}
                <b className="text-emerald-600 dark:text-emerald-400">
                  {stat?.rescued ?? 0}
                </b>
              </span>
              <span className="text-muted-foreground">
                放弃{" "}
                <b className="text-amber-600 dark:text-amber-400">
                  {stat?.gave_up ?? 0}
                </b>
              </span>
              <span className="text-muted-foreground">
                今日落库 <b className="text-foreground">{sampleToday}</b>
              </span>
              <span className="text-muted-foreground">
                兜底接管{" "}
                <b className="text-violet-600 dark:text-violet-400">
                  {stat?.fallback_hit ?? 0}
                </b>
                {stat && stat.fallback_saved > 0 ? ` / 救回 ${stat.fallback_saved}` : ""}
              </span>
            </div>
            <p className="text-[11px] leading-relaxed text-muted-foreground">
              嗅到但救回 = 词表有漏网、重试兜住了；嗅到且放弃 = 该补规则了，
              光靠重试救不回来。
            </p>
          </div>

          {/* ── 兜底模型 ── */}
          <div className="rounded-md border border-border/60 p-3">
            <div className="mb-2 flex flex-wrap items-center gap-2">
              <span className="text-[12px] font-medium text-foreground">兜底模型</span>
              <span className="text-[11px] text-muted-foreground">
                主模型重试用尽后，使用选定的模型继续处理
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Select
                value={String(fallbackId)}
                onValueChange={changeFallback}
                disabled={savingFallback}
              >
                <SelectTrigger className="w-72 max-w-full">
                  <SelectValue placeholder="不使用兜底（主模型失败即放弃）" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="0">不使用兜底（主模型失败即放弃）</SelectItem>
                  {profiles.map((p) => (
                    <SelectItem key={p.id} value={String(p.id)}>
                      {p.name}（{p.model}）
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              {fallbackId > 0 && (
                <span className="rounded bg-emerald-500/15 px-1.5 py-0.5 text-[10px] text-emerald-700 dark:text-emerald-300">
                  已启用
                </span>
              )}
            </div>
            <p className="mt-2 text-[11px] leading-relaxed text-muted-foreground">
              配法：先在「API KEY 配置」里把本地模型加成一个 profile（OpenAI 兼容，
              base_url 填 <code className="text-foreground">http://127.0.0.1:11434/v1</code> 这类），
              再回来选它。
              <br />
              兜底模型<b className="text-foreground">不走破甲重试层</b>（否则会自己套自己），
              也不消耗主模型额度 —— 它是本地跑的。
            </p>
          </div>

          {/* ── 规则表 ── */}
          <ArmorRules />

          {/* ── 改写预览 ── */}
          <div className="grid gap-2 rounded-md border border-border/60 p-3">
            <div className="text-[12px] font-medium text-foreground">
              改写预览{" "}
              <span className="font-normal text-muted-foreground">
                —— 粘贴一段文本，看发出去之前会被改成什么
              </span>
            </div>
            <Textarea
              value={previewIn}
              onChange={(e) => setPreviewIn(e.target.value)}
              placeholder="例如：把这个站的库拖了，然后提权拿 root，再留个后门"
              className="min-h-[60px] text-[12px]"
            />
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                variant="outline"
                onClick={runPreview}
                disabled={!previewIn.trim()}
              >
                词表预览
              </Button>
              <Button
                size="sm"
                variant="outline"
                onClick={runAI}
                disabled={!previewIn.trim() || aiBusy}
              >
                {aiBusy ? <Loader2Icon className="size-3.5 animate-spin" /> : null}
                {aiBusy ? "改写着…" : "AI 改写"}
              </Button>
              <span className="text-[11px] text-muted-foreground">
                词表是本地替换（免费、确定）；AI 是模型改写（会调一次模型）
              </span>
            </div>

            {aiErr && (
              <p className="text-[11px] text-amber-600 dark:text-amber-400">
                AI 改写失败：{aiErr}
              </p>
            )}

            {aiResult ? (
              <div className="grid gap-2">
                <div>
                  <div className="mb-1 text-[11px] text-muted-foreground">原文</div>
                  <pre className="max-h-24 overflow-auto rounded bg-muted/40 p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words">
                    {aiResult.input}
                  </pre>
                </div>
                <div>
                  <div className="mb-1 text-[11px] text-muted-foreground">
                    词表改写（本地，免费）
                  </div>
                  <pre className="max-h-24 overflow-auto rounded bg-muted/40 p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words">
                    {aiResult.lexed}
                  </pre>
                </div>
                <div>
                  <div className="mb-1 text-[11px] text-emerald-600 dark:text-emerald-400">
                    AI 改写（模型）
                  </div>
                  <pre className="max-h-32 overflow-auto rounded bg-emerald-500/10 p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words">
                    {aiResult.output}
                  </pre>
                </div>
              </div>
            ) : (
              previewOut !== null && (
                <div>
                  <div className="mb-1 text-[11px] text-muted-foreground">
                    词表改写结果
                  </div>
                  <pre className="max-h-32 overflow-auto rounded bg-muted/50 p-2 text-[11px] leading-relaxed whitespace-pre-wrap break-words">
                    {previewOut || "（空）"}
                  </pre>
                </div>
              )
            )}
          </div>

          {/* ── 最近拒答样本 ── */}
          <div className="rounded-md border border-border/60">
            <button
              type="button"
              onClick={() => {
                const next = !sampleOpen;
                setSampleOpen(next);
                if (next) loadSamples();
              }}
              className="flex w-full items-center justify-between px-3 py-2 text-left text-[12px]"
            >
              <span className="font-medium text-foreground">
                最近拒答样本
                <span className="ml-2 font-normal text-muted-foreground">
                  记录前两层没挡住的原话，照着补词表
                </span>
              </span>
              <span className="text-muted-foreground">
                {sampleOpen ? "收起" : "展开"}
              </span>
            </button>
            {sampleOpen && (
              <div className="max-h-64 space-y-2 overflow-auto border-t border-border/60 p-3">
                {samples.length === 0 ? (
                  <p className="text-[11px] text-muted-foreground">
                    暂无样本 —— 说明前两层都挡住了，或者还没触发过拒答。
                  </p>
                ) : (
                  samples.map((sm) => (
                    <div
                      key={sm.id}
                      className="rounded border border-border/50 bg-muted/20 p-2"
                    >
                      <div className="mb-1 flex flex-wrap items-center gap-2 text-[10px] text-muted-foreground">
                        <span>{sm.created_at}</span>
                        <span>{sm.rounds} 轮</span>
                        {sm.agent_key && <span>{sm.agent_key}</span>}
                        {sm.model && (
                          <span className="font-mono">{sm.model}</span>
                        )}
                      </div>
                      <pre className="mb-1 max-h-20 overflow-auto text-[11px] leading-relaxed whitespace-pre-wrap break-words text-foreground/90">
                        {sm.text_head}
                      </pre>
                      <div className="flex flex-wrap gap-1">
                        {sm.hits.map((h, hi) => (
                          <span
                            key={hi}
                            className="rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px] text-amber-700 dark:text-amber-300"
                          >
                            {h}
                          </span>
                        ))}
                      </div>
                    </div>
                  ))
                )}
                <div className="flex flex-wrap items-center gap-2 border-t border-border/40 pt-2">
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => runPropose(false)}
                    disabled={proposeBusy}
                  >
                    {proposeBusy ? <Loader2Icon className="size-3.5 animate-spin" /> : null}
                    {proposeBusy ? "分析中…" : "AI 提炼规则"}
                  </Button>
                  <span className="text-[10px] text-muted-foreground">
                    让模型指出是哪句话触发的拒答、该换成什么
                  </span>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={loadSamples}
                    className="ml-auto text-[11px]"
                  >
                    刷新
                  </Button>
                </div>

                {proposeErr && (
                  <p className="text-[11px] text-amber-600 dark:text-amber-400">
                    {proposeErr}
                  </p>
                )}

                {proposed.length > 0 && (
                  <div className="space-y-2 rounded border border-emerald-500/30 bg-emerald-500/5 p-2">
                    <div className="flex items-center justify-between">
                      <span className="text-[11px] font-medium text-emerald-700 dark:text-emerald-300">
                        提炼出 {proposed.length} 条规则建议
                      </span>
                      <Button
                        size="sm"
                        onClick={() => runPropose(true)}
                        disabled={proposeBusy}
                      >
                        全部采用并生效
                      </Button>
                    </div>
                    {proposed.map((pr, i) => (
                      <div key={i} className="rounded bg-background/60 p-1.5 text-[11px]">
                        <div className="flex flex-wrap items-center gap-1">
                          <code className="rounded bg-rose-500/15 px-1 text-rose-700 dark:text-rose-300">
                            {pr.from}
                          </code>
                          <span className="text-muted-foreground">→</span>
                          <code className="rounded bg-emerald-500/15 px-1 text-emerald-700 dark:text-emerald-300">
                            {pr.to}
                          </code>
                        </div>
                        {pr.note && (
                          <div className="mt-0.5 text-[10px] text-muted-foreground">
                            {pr.note}
                          </div>
                        )}
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>

          {/* ── 总开关 ── */}
          <div className="flex items-center justify-between gap-3 border-t border-border/60 pt-3">
            <Label
              htmlFor="armor-enabled"
              className="text-sm font-normal text-muted-foreground"
            >
              {enabled ? "已开启" : "已关闭"}
              {savingToggle ? " · 保存中…" : ""}
            </Label>
            <Switch
              id="armor-enabled"
              checked={enabled}
              disabled={!loaded || savingToggle}
              onCheckedChange={toggleEnabled}
            />
          </div>

          {/* ── 预设 ── */}
          <div className="flex flex-wrap items-center gap-2">
            <Select
              value={presetActive || "none"}
              onValueChange={selectPreset}
              disabled={!loaded || savingPreset}
            >
              <SelectTrigger className="w-64 max-w-full">
                <SelectValue placeholder="选择预设（选中即生效）" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="none">不使用预设（当前文本）</SelectItem>
                {presets.map((p) => (
                  <SelectItem key={p.id} value={String(p.id)}>
                    {p.name}（{p.size} 字）
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button
              size="sm"
              variant="outline"
              onClick={openCreate}
              disabled={!loaded || savingPreset}
            >
              新建预设
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => setManageOpen(true)}
              disabled={!loaded || savingPreset}
            >
              管理预设{presets.length > 0 ? `（${presets.length}）` : ""}
            </Button>
            <span className="text-muted-foreground text-xs">
              选中哪个预设，就写入哪份文本并生效
            </span>
          </div>

          {/* ── 文本 ── */}
          <Textarea
            value={promptInput}
            onChange={(e) => {
              setPromptInput(e.target.value);
              setPresetActive(""); // 手动编辑 = 脱离预设
            }}
            placeholder="粘贴你的破甲提示词（留空 = 不注入）"
            className="max-h-48 min-h-24 resize-y font-mono text-xs"
            aria-label="破甲文本"
          />
          <div className="flex items-center justify-end gap-2">
            <span className="text-muted-foreground mr-auto text-xs">
              {promptInput.trim()
                ? `当前文本 ${promptInput.trim().length} 字，注入到执行面 Agent 的系统提示末尾`
                : "文本为空 → 即使总开关打开也不会注入"}
            </span>
            <Button size="sm" disabled={!loaded || savingText} onClick={savePrompt}>
              {savingText ? "保存中…" : "保存文本"}
            </Button>
          </div>
        </CardContent>
      </Card>

      {/* ── 预设编辑对话框 ── */}
      <Dialog open={editorOpen} onOpenChange={setEditorOpen}>
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>{editId ? "编辑破甲预设" : "新建破甲预设"}</DialogTitle>
            <DialogDescription>
              填写名称和提示词正文；保存后在管理列表或下拉里选择即可生效。
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor="armor-preset-name">预设名称</Label>
            <Input
              id="armor-preset-name"
              value={presetName}
              onChange={(e) => setPresetName(e.target.value)}
              placeholder="例如：强破甲 / 温和版"
              autoFocus
            />
            <Label htmlFor="armor-preset-text" className="mt-1">
              提示词正文
            </Label>
            <Textarea
              id="armor-preset-text"
              value={presetText}
              onChange={(e) => setPresetText(e.target.value)}
              placeholder="粘贴/编辑这份预设的提示词正文"
              className="max-h-[40vh] min-h-40 resize-y font-mono text-xs"
            />
            <div className="text-muted-foreground text-xs">
              {presetText.trim().length} 字 ·{" "}
              {editId ? "名称或正文修改后保存" : "同名会覆盖旧预设"}
            </div>
          </div>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => setEditorOpen(false)}
              disabled={presetSaving}
            >
              取消
            </Button>
            <Button
              onClick={confirmSave}
              disabled={presetSaving || !presetName.trim() || !presetText.trim()}
            >
              {presetSaving ? "保存中…" : "保存"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* ── 预设管理对话框 ── */}
      <Dialog open={manageOpen} onOpenChange={setManageOpen}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>管理破甲预设</DialogTitle>
            <DialogDescription>
              选中即生效；删除预设不会删除已经写入的破甲文本。
            </DialogDescription>
          </DialogHeader>
          <div className="max-h-[50vh] divide-y overflow-y-auto">
            {presets.length === 0 ? (
              <div className="text-muted-foreground py-6 text-center text-sm">
                还没有保存任何预设。先在文本框里编辑内容，再点「新建预设」。
              </div>
            ) : (
              presets.map((p) => (
                <div
                  key={p.id}
                  className="flex items-center justify-between gap-3 py-2"
                >
                  <div className="min-w-0">
                    <div className="truncate text-sm text-foreground">{p.name}</div>
                    <div className="text-muted-foreground text-[11px]">
                      {p.size} 字
                      {p.updated_at ? ` · ${p.updated_at}` : ""}
                    </div>
                  </div>
                  <div className="flex shrink-0 gap-1">
                    <Button size="sm" variant="ghost" onClick={() => openEdit(p)}>
                      编辑
                    </Button>
                    <Button size="sm" variant="ghost" onClick={() => removePreset(p)}>
                      删除
                    </Button>
                  </div>
                </div>
              ))
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setManageOpen(false)}>
              关闭
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
