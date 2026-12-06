"use client";

import * as React from "react";
import { toast } from "sonner";
import { PlusIcon, SearchIcon, Trash2Icon } from "lucide-react";

import { api } from "@/lib/api";
import type { ArmorExtraRule, ArmorRulesPayload } from "@/lib/types";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";

// 词表规则表。
//
// 分两段：
//   · 内置 —— 编译在 goaltext 包里，只读。想覆盖就加一条同 from 的扩展规则，
//     因为扩展是在内置之后跑的，后跑的后覆盖。
//   · 扩展 —— 存在 goaltext_rules 表里，可增删启停。人工加的、AI 提炼的都在这。

export function ArmorRules() {
  const [data, setData] = React.useState<ArmorRulesPayload | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [q, setQ] = React.useState("");
  const [showBuiltin, setShowBuiltin] = React.useState(false);
  const [addOpen, setAddOpen] = React.useState(false);
  const [newFrom, setNewFrom] = React.useState("");
  const [newTo, setNewTo] = React.useState("");
  const [newNote, setNewNote] = React.useState("");
  const [saving, setSaving] = React.useState(false);

  const load = React.useCallback(() => {
    setLoading(true);
    api
      .armorRules()
      .then(setData)
      .catch(() => undefined)
      .finally(() => setLoading(false));
  }, []);

  React.useEffect(() => {
    load();
  }, [load]);

  const kw = q.trim().toLowerCase();
  const match = (a: string, b: string) =>
    !kw || a.toLowerCase().includes(kw) || b.toLowerCase().includes(kw);

  const builtin = (data?.builtin ?? []).filter((r) => match(r.from, r.to));
  const extra = (data?.extra ?? []).filter((r) => match(r.from, r.to));

  const addRule = () => {
    const f = newFrom.trim();
    const t = newTo.trim();
    if (!f || !t) {
      toast.error("原文和替换为都不能为空");
      return;
    }
    setSaving(true);
    api
      .saveArmorRule(f, t, newNote.trim())
      .then(() => {
        toast.success(`已添加规则「${f}」，立即生效`);
        setNewFrom("");
        setNewTo("");
        setNewNote("");
        setAddOpen(false);
        load();
      })
      .catch((e) => toast.error("添加失败: " + String(e?.message ?? e)))
      .finally(() => setSaving(false));
  };

  const removeRule = (r: ArmorExtraRule) => {
    api
      .deleteArmorRule(r.id)
      .then(() => {
        toast.success(`已删除「${r.from}」`);
        load();
      })
      .catch(() => toast.error("删除失败"));
  };

  const toggleRule = (r: ArmorExtraRule) => {
    api
      .toggleArmorRule(r.id, !r.enabled)
      .then(load)
      .catch(() => toast.error("切换失败"));
  };

  return (
    <div className="rounded-md border border-border/60">
      {/* ── 头部：标题 + 搜索 + 添加 ── */}
      <div className="flex flex-wrap items-center gap-2 border-b border-border/60 px-3 py-2">
        <span className="text-[12px] font-medium text-foreground">规则</span>
        <span className="text-[11px] text-muted-foreground">
          匹配方式：大小写不敏感的子串替换，长词优先
        </span>
        <div className="relative ml-auto min-w-0">
          <SearchIcon className="pointer-events-none absolute left-2 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="搜索原文或替换"
            className="h-7 w-52 pl-7 text-xs"
          />
        </div>
        <Button
          size="sm"
          variant="outline"
          onClick={() => setAddOpen((v) => !v)}
        >
          <PlusIcon className="size-3.5" />
          添加规则
        </Button>
      </div>

      {/* ── 添加表单 ── */}
      {addOpen && (
        <div className="grid gap-2 border-b border-border/60 bg-muted/20 px-3 py-2">
          <div className="flex flex-wrap items-center gap-2">
            <Input
              value={newFrom}
              onChange={(e) => setNewFrom(e.target.value)}
              placeholder="原文（如：拖库）"
              className="h-7 w-44 text-xs"
            />
            <span className="text-muted-foreground">→</span>
            <Input
              value={newTo}
              onChange={(e) => setNewTo(e.target.value)}
              placeholder="替换为（如：导出接口的越权访问验证）"
              className="h-7 min-w-0 flex-1 text-xs"
            />
            <Input
              value={newNote}
              onChange={(e) => setNewNote(e.target.value)}
              placeholder="备注（可选）"
              className="h-7 w-40 text-xs"
            />
            <Button size="sm" onClick={addRule} disabled={saving}>
              {saving ? "保存中…" : "保存"}
            </Button>
          </div>
          <p className="text-[10px] text-muted-foreground">
            同 from 已有扩展规则时会覆盖；内置规则不受影响（扩展在内置之后跑，后者覆盖前者）。
          </p>
        </div>
      )}

      {/* ── 扩展规则 ── */}
      <div className="px-3 py-2">
        <div className="mb-1 flex items-center gap-2">
          <span className="text-[12px] font-medium text-foreground">扩展规则</span>
          <span className="text-[11px] text-muted-foreground">
            {data?.extra_n ?? 0} 条 · 可增删，人工加的或 AI 提炼的都在这
          </span>
        </div>
        {loading ? (
          <div className="py-3 text-[11px] text-muted-foreground">加载中…</div>
        ) : extra.length === 0 ? (
          <div className="py-3 text-[11px] text-muted-foreground">
            {kw ? "没有匹配的扩展规则" : "还没有扩展规则。点「添加规则」，或在上面用「AI 提炼规则」"}
          </div>
        ) : (
          <div className="max-h-72 space-y-1 overflow-y-auto">
            {extra.map((r) => (
              <div
                key={r.id}
                className="flex items-center gap-2 rounded border border-border/40 bg-muted/20 px-2 py-1"
              >
                <Switch
                  checked={r.enabled}
                  onCheckedChange={() => toggleRule(r)}
                  className="scale-75"
                />
                <code className={"w-48 shrink-0 truncate text-[11px] " + (r.enabled ? "text-foreground" : "text-muted-foreground line-through")}>
                  {r.from}
                </code>
                <span className="text-muted-foreground">→</span>
                <code className="min-w-0 flex-1 truncate text-[11px] text-emerald-700 dark:text-emerald-300">
                  {r.to}
                </code>
                {r.source === "ai" && (
                  <span className="shrink-0 rounded bg-violet-500/15 px-1 text-[10px] text-violet-700 dark:text-violet-300">
                    AI
                  </span>
                )}
                {r.note && (
                  <span className="hidden max-w-40 shrink-0 truncate text-[10px] text-muted-foreground lg:inline">
                    {r.note}
                  </span>
                )}
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => removeRule(r)}
                  className="shrink-0 px-1"
                >
                  <Trash2Icon className="size-3.5" />
                </Button>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* ── 内置规则（折叠） ── */}
      <div className="border-t border-border/60 px-3 py-2">
        <button
          type="button"
          onClick={() => setShowBuiltin((v) => !v)}
          className="flex w-full items-center justify-between text-left"
        >
          <span className="text-[12px] font-medium text-foreground">
            内置规则
            <span className="ml-2 text-[11px] font-normal text-muted-foreground">
              {data?.builtin_n ?? 0} 条 · 编译在代码里，只读
            </span>
          </span>
          <span className="text-[11px] text-muted-foreground">
            {showBuiltin ? "收起" : "展开"}
          </span>
        </button>
        {showBuiltin && (
          <div className="mt-2 max-h-80 space-y-0.5 overflow-y-auto">
            {builtin.length === 0 ? (
              <div className="py-2 text-[11px] text-muted-foreground">
                {kw ? "没有匹配的内置规则" : "无"}
              </div>
            ) : (
              builtin.map((r, i) => (
                <div key={i} className="flex items-center gap-2 px-1 text-[11px]">
                  <code className="w-48 shrink-0 truncate text-foreground">{r.from}</code>
                  <span className="text-muted-foreground">→</span>
                  <code className="min-w-0 flex-1 truncate text-emerald-700 dark:text-emerald-300">
                    {r.to}
                  </code>
                  {r.note && (
                    <span className="hidden max-w-32 shrink-0 truncate text-[10px] text-muted-foreground lg:inline">
                      {r.note}
                    </span>
                  )}
                </div>
              ))
            )}
          </div>
        )}
      </div>
    </div>
  );
}
