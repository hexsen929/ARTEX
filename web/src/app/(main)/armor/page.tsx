"use client";

// 破甲模式独立页。
//
// 从【系统配置】里拆出来单独成页，理由：那页混着代理、并发、工作目录、
// 各种开关，破甲的「四层防线」在里面完全看不出是一套机制。拆出来之后
// 三层防线的实时计数、规则改写预览、拒答样本回看都在同一屏，
// 出问题（放弃 > 0）能立刻看到原文和命中词。

import { SwordIcon } from "lucide-react";

import { ArmorPanel } from "@/components/armor-panel";

export default function ArmorPage() {
  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-3 p-3">
      <div className="flex flex-wrap items-center gap-2">
        <SwordIcon className="size-4 text-muted-foreground" />
        <span className="text-sm font-medium">破甲模式</span>
        <span className="text-xs text-muted-foreground">
          系统提示 · 词表改写 · 拒答重试 · 兜底模型与样本记录
        </span>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <ArmorPanel />
      </div>
    </div>
  );
}
