"use client";
import * as React from "react";
import Link from "next/link";
import { Activity, BellRing, Route, ShieldCheck, Target } from "lucide-react";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { StatusBadge } from "@/components/status-badge";
import { TaskNoiseControl } from "@/components/task-noise-control";
import { api } from "@/lib/api";
import type { Finding, NotificationDelivery, Task } from "@/lib/types";
import { t } from "@/i18n";

type Snapshot = { tasks: Task[]; findings: Finding[]; notifications: NotificationDelivery[]; updatedAt: number };

export function OperationsPanel() {
  const [data,setData]=React.useState<Snapshot|null>(null);
  const [error,setError]=React.useState("");
  const refresh=React.useCallback(async()=>{
    try {
      const [taskRows,findings,deliveryPage]=await Promise.all([api.tasks(),api.findings(),api.notifyDeliveries({page:1,pageSize:5})]);
      setData({tasks:taskRows.tasks,findings,notifications:deliveryPage.deliveries,updatedAt:Date.now()});
      setError("");
    } catch(reason) {setError(reason instanceof Error?reason.message:String(reason));}
  },[]);
  React.useEffect(()=>{void refresh();const timer=window.setInterval(()=>void refresh(),30_000);return()=>window.clearInterval(timer);},[refresh]);
  const active=React.useMemo(()=>data?.tasks.filter(row=>!row.paused&&["created","queued","running"].includes(row.status))??[],[data]);
  const confirmed=React.useMemo(()=>data?.findings.filter(row=>!["false_positive","ignored","duplicate"].includes(row.status)).length??0,[data]);
  return <section aria-label={t("Operations overview")} className="space-y-3">
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <Card><CardHeader className="pb-2"><CardDescription className="flex items-center gap-2"><ShieldCheck className="size-4"/>{t("Target controls")}</CardDescription><CardTitle className="text-base">{t("Scoped task execution")}</CardTitle></CardHeader><CardContent className="text-xs text-muted-foreground">{t("Actions remain bound to task scope, configured request levels and approval rules.")}</CardContent></Card>
      <Card><CardHeader className="pb-2"><CardDescription className="flex items-center gap-2"><Activity className="size-4"/>{t("Attack workflow")}</CardDescription><CardTitle className="text-base">{t("Discover · assess · verify · report")}</CardTitle></CardHeader><CardContent className="text-xs text-muted-foreground">{t("Workers record evidence and findings while the planner tracks open directions.")}</CardContent></Card>
      <Card><CardHeader className="pb-2"><CardDescription className="flex items-center gap-2"><Target className="size-4"/>{t("Confirmed findings")}</CardDescription><CardTitle className="text-base">{confirmed}</CardTitle></CardHeader><CardContent className="text-xs text-muted-foreground">{t("False-positive and dismissed records are excluded.")}</CardContent></Card>
      <Card><CardHeader className="pb-2"><CardDescription className="flex items-center gap-2"><BellRing className="size-4"/>{t("Notification delivery")}</CardDescription><CardTitle className="text-base">{data?.notifications.length??"—"}</CardTitle></CardHeader><CardContent className="text-xs text-muted-foreground">{t("Recent delivery attempts across configured channels.")}</CardContent></Card>
    </div>
    <div className="grid gap-3 xl:grid-cols-[minmax(0,1.5fr)_minmax(240px,1fr)]">
    <Card><CardHeader className="pb-2"><CardTitle className="flex items-center gap-2 text-base"><Route className="size-4"/>{t("Current tasks")}</CardTitle><CardDescription>{error||t("Paused and terminal tasks stay out of the active list. Refreshes every 30 seconds.")}</CardDescription></CardHeader><CardContent className="grid gap-2 sm:grid-cols-2">
      {active.slice(0,8).map(row=><div key={row.id} className="flex min-w-0 flex-wrap items-center gap-2 rounded-md border p-2"><Link href={`/function/tasks/detail?id=${encodeURIComponent(row.id)}`} className="min-w-0 flex-1 truncate text-sm font-medium hover:underline">{row.description||row.id}</Link><StatusBadge domain="task" value={row.status} dot className="text-[10px]"/><TaskNoiseControl task={row}/></div>)}
      {data&&active.length===0&&<p className="text-sm text-muted-foreground">{t("No currently active tasks")}</p>}
    </CardContent></Card>
    <Card><CardHeader className="pb-2"><CardTitle className="text-base">{t("Recent notification deliveries")}</CardTitle><CardDescription>{t("Telegram, webhook, email and other configured channels")}</CardDescription></CardHeader><CardContent className="space-y-2">
      {data?.notifications.map(item=><div key={item.id} className="flex min-w-0 items-center gap-2 rounded-md border p-2 text-xs"><span className="min-w-0 flex-1 truncate">{item.title||item.event_kind}</span><StatusBadge domain="delivery" value={item.state} className="text-[10px]"/></div>)}
      {data&&data.notifications.length===0&&<p className="text-xs text-muted-foreground">{t("No recent notification deliveries")}</p>}
    </CardContent></Card>
    </div>
  </section>;
}
