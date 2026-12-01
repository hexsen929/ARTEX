"use client";

import * as React from "react";

import Link from "next/link";

import { ActivityIcon, ChevronDownIcon } from "lucide-react";
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";

import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { intlLocale, t } from "@/i18n";
import { http } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import { setVisibleInterval } from "@/lib/polling";
import { isSidebarStatus, resourceChartPoints, resourcePercentLabel, type SidebarStatus } from "@/lib/runtime-status";

export function RuntimeStatus() {
  const [status, setStatus] = React.useState<SidebarStatus | null>(null);
  const [failed, setFailed] = React.useState(false);
  const [open, setOpen] = React.useState(false);
  React.useEffect(() => {
    let disposed = false;
    const load = async () => {
      try {
        const next = await http<unknown>("/sidebar-status");
        if (!isSidebarStatus(next)) throw new Error("Invalid runtime status response");
        if (!disposed) {
          setStatus(next);
          setFailed(false);
        }
      } catch {
        if (!disposed) setFailed(true);
      }
    };
    void load();
    const stop = setVisibleInterval(load, 5000);
    return () => {
      disposed = true;
      stop();
    };
  }, []);
  const resources = status?.resources;
  const current = resources?.current;
  const sampled = current ? new Date(current.at).getTime() : 0;
  const chartEnd = sampled || Date.now();
  const chart = resourceChartPoints(resources?.history ?? [], chartEnd);
  const stale = failed || resources?.status === "stale" || resources?.status === "unavailable";
  const summary = status
    ? `${t("Running")} ${status.tasks.running} · ${t("Queued")} ${status.tasks.queued}`
    : t("Loading");
  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="rounded-md border border-sidebar-border p-2 text-xs group-data-[collapsible=icon]:hidden"
    >
      <CollapsibleTrigger className="flex w-full items-center gap-2 text-left" aria-label={t("Host resources")}>
        <ActivityIcon className="size-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" />
        <span className="min-w-0 flex-1 truncate">{t("Runtime status")}</span>
        <ChevronDownIcon className={`size-3.5 transition-transform ${open ? "rotate-180" : ""}`} />
      </CollapsibleTrigger>
      <p className="mt-1 truncate text-muted-foreground" aria-live="polite">
        {stale ? t("Resource sampling unavailable") : summary}
      </p>
      <CollapsibleContent className="mt-2 space-y-2">
        <Link prefetch={false} href="/function/tasks" className="block text-muted-foreground hover:underline">
          {t("Paused")}: {status?.tasks.paused ?? "—"} · {t("Tasks")}: {status?.tasks.total ?? "—"}
        </Link>
        <dl className="grid grid-cols-3 gap-1 tabular-nums">
          <div title={t("CPU")}><dt className="text-blue-600 dark:text-blue-400">{t("CPU")}</dt><dd>{resourcePercentLabel(stale ? null : current?.cpu_percent)}</dd></div>
          <div title={current?.memory_total_bytes ? `${formatBytes(current.memory_used_bytes)} / ${formatBytes(current.memory_total_bytes)}` : undefined}><dt className="text-violet-600 dark:text-violet-400">{t("Memory")}</dt><dd>{resourcePercentLabel(stale ? null : current?.memory_percent)}</dd></div>
          <div title={current?.disk_total_bytes ? `${formatBytes(current.disk_used_bytes)} / ${formatBytes(current.disk_total_bytes)}` : undefined}><dt className="text-emerald-600 dark:text-emerald-400">{t("Disk")}</dt><dd>{resourcePercentLabel(stale ? null : current?.disk_percent)}</dd></div>
        </dl>
        <div className="h-24 w-full" role="img" aria-label={t("CPU, memory and disk utilization over the last minute")}>
          <ResponsiveContainer width="100%" height="100%" initialDimension={{ width: 210, height: 96 }}>
            <LineChart data={chart} margin={{ top: 4, right: 4, bottom: 0, left: -12 }} accessibilityLayer>
              <CartesianGrid vertical={false} stroke="currentColor" strokeOpacity={0.1} />
              <XAxis dataKey="sample_time" type="number" domain={[chartEnd - 60_000, chartEnd]} hide />
              <YAxis domain={[0, 100]} ticks={[0, 50, 100]} tick={{ fontSize: 9 }} tickFormatter={(value) => `${value}%`} width={36} axisLine={false} tickLine={false} />
              <Tooltip
                labelFormatter={(value) => new Date(Number(value)).toLocaleTimeString(intlLocale)}
                formatter={(value) => resourcePercentLabel(typeof value === "number" ? value : null)}
                contentStyle={{ fontSize: 11, background: "var(--popover)", borderColor: "var(--border)", borderRadius: 6 }}
              />
              <Line dataKey="cpu_percent" name={t("CPU")} stroke="#3b82f6" strokeWidth={1.5} dot={false} connectNulls={false} isAnimationActive={false} />
              <Line dataKey="memory_percent" name={t("Memory")} stroke="#8b5cf6" strokeWidth={1.5} dot={false} connectNulls={false} isAnimationActive={false} />
              <Line dataKey="disk_percent" name={t("Disk")} stroke="#10b981" strokeWidth={1.5} dot={false} connectNulls={false} isAnimationActive={false} />
            </LineChart>
          </ResponsiveContainer>
        </div>
        <div className="flex justify-between text-[10px] text-muted-foreground"><span>{t("60 seconds ago")}</span><span>{t("Now")}</span></div>
        <p className="text-[10px] text-muted-foreground">
          {current ? t("Updated {time}", { time: new Date(current.at).toLocaleTimeString(intlLocale) }) : t("Waiting for the first host sample")}
        </p>
        {resources?.status === "partial" && <p className="text-[10px] text-muted-foreground">{t("Some host metrics are unavailable")}</p>}
      </CollapsibleContent>
    </Collapsible>
  );
}
