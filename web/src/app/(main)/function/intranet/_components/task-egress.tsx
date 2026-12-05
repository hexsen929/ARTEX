"use client";

import * as React from "react";
import { GlobeIcon, Loader2Icon, RefreshCwIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { t } from "@/i18n";
import { intranetAPI, type IntranetScope, type TaskEgressReport, type TaskEgressRoute } from "@/lib/intranet-api";
import { setVisibleInterval } from "@/lib/polling";

function routeKey(route: TaskEgressRoute) {
  return JSON.stringify([route.mode, route.address, route.tunnel_id, route.pool_node_id, route.capture, route.error]);
}

export function TaskEgress({ scope }: { scope: IntranetScope }) {
  const [status, setStatus] = React.useState<TaskEgressReport | null>(null);
  const [report, setReport] = React.useState<TaskEgressReport | null>(null);
  const [error, setError] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [compareDirect, setCompareDirect] = React.useState(false);
  const generation = React.useRef(0);
  const probing = React.useRef(false);
  const lifetime = React.useRef<AbortController | null>(null);

  React.useEffect(() => {
    const controller = new AbortController();
    lifetime.current = controller;
    let reading = false;
    setStatus(null); setReport(null); setError(""); setBusy(false); setCompareDirect(false);
    probing.current = false;
    async function load() {
      if (reading || probing.current) return;
      reading = true;
      const version = ++generation.current;
      try {
        const next = await intranetAPI.egress(scope, controller.signal);
        if (controller.signal.aborted || version !== generation.current) return;
        if (next.task_id !== Number(scope.taskId)) throw new Error(t("Egress response does not match the selected task."));
        setStatus(next); setError("");
        setReport((current) => current && routeKey(current.route) === routeKey(next.route) ? current : null);
      } catch (reason) {
        if (!controller.signal.aborted && version === generation.current) {
          setStatus(null); setReport(null);
          setError(reason instanceof Error ? reason.message : String(reason));
        }
      } finally { reading = false; }
    }
    void load();
    const stop = setVisibleInterval(() => { void load(); }, 10000);
    return () => { controller.abort(); generation.current++; stop(); lifetime.current = null; };
  }, [scope.taskId, scope.companyId]);

  async function probe() {
    const signal = lifetime.current?.signal;
    if (probing.current || !signal || signal.aborted) return;
    const version = ++generation.current;
    probing.current = true;
    setBusy(true); setReport(null); setError("");
    try {
      const next = await intranetAPI.probeEgress(scope, compareDirect, signal);
      if (signal.aborted || version !== generation.current) return;
      if (next.task_id !== Number(scope.taskId)) throw new Error(t("Egress response does not match the selected task."));
      setStatus(next); setReport(next);
    } catch (reason) {
      if (!signal.aborted && version === generation.current) setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      if (!signal.aborted && version === generation.current) { probing.current = false; setBusy(false); }
    }
  }

  const route = status?.route;
  const mode = route?.mode === "direct" ? t("Direct connection")
    : route?.mode === "global" ? t("Global proxy / proxy pool")
    : route?.mode === "tunnel" ? t("Task tunnel")
    : route?.mode === "blocked" ? t("Outbound blocked") : t("Loading");

  return <Card className="gap-3 py-4" data-testid="task-egress">
    <CardHeader className="gap-2">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <CardTitle className="flex items-center gap-2 text-base"><GlobeIcon className="size-4" />{t("Task outbound IP")}</CardTitle>
        <Button size="sm" variant="outline" disabled={busy || !status || route?.mode === "blocked"} onClick={() => void probe()}>
          {busy ? <Loader2Icon className="animate-spin" /> : <RefreshCwIcon />}{t("Check outbound IP")}
        </Button>
      </div>
      <CardDescription>{t("Checks the task's actual proxy chain. The echo service sees this IP; destination routing rules may use a different exit for the test website.")}</CardDescription>
    </CardHeader>
    <CardContent className="space-y-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-muted-foreground">{t("Current route")}</span>
        <Badge variant={route?.mode === "blocked" || route?.mode === "direct" ? "outline" : "secondary"}>{mode}</Badge>
        {route?.tunnel_id && <span>#{route.tunnel_id}</span>}
        {route?.address && <code className="break-all text-xs">{route.address}</code>}
        {route?.pool_node_id && <span className="break-all text-xs">{t("Pool node")}: {route.pool_node_id}</span>}
        {route && <span className="text-muted-foreground text-xs">{route.capture ? t("Traffic capture on") : t("Traffic capture off")}</span>}
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <div><p className="text-muted-foreground text-xs">{t("Task chain IP")}</p><p className="mt-1 break-all font-mono" data-testid="task-egress-ip">{busy ? t("Checking…") : report?.task?.ok ? report.task.ip : report?.task?.error || t("Not checked yet")}</p></div>
        {report?.direct && <div><p className="text-muted-foreground text-xs">{t("Local direct IP (comparison)")}</p><p className="mt-1 break-all font-mono">{report.direct.ok ? report.direct.ip : report.direct.error}</p></div>}
      </div>
      <label className="flex items-start gap-2 text-muted-foreground text-xs"><input className="mt-0.5" type="checkbox" checked={compareDirect} disabled={busy} onChange={(event) => setCompareDirect(event.target.checked)} />{t("Also compare the local direct IP (sends a separate request without a proxy)")}</label>
      {route?.mode === "direct" && <p role="alert" className="text-amber-700 dark:text-amber-400">{t("This task is configured for direct access. The test website may see your local public IP.")}</p>}
      {report?.same_ip === true && <p role="alert" className="text-amber-700 dark:text-amber-400">{t("The task and local direct IP are the same. This alone cannot confirm a proxy bypass; check the proxy's routing rules.")}</p>}
      {(error || route?.error) && <p role="alert" className="break-all text-destructive">{error || route?.error}</p>}
      {report?.task && !report.task.ok && <p role="alert" className="text-destructive">{t("The task IP could not be verified. A direct result is never substituted for it.")}</p>}
      {report?.checked_at && <p className="text-muted-foreground text-xs">{t("Checked at")}: {new Date(report.checked_at).toLocaleString()} · {t("Echo service")}: api.ipify.org</p>}
    </CardContent>
  </Card>;
}
