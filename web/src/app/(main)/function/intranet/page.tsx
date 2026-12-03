"use client";

import * as React from "react";
import Link from "next/link";
import { RefreshCwIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { resolveWorkspaceTask } from "@/lib/intranet-workspace";
import { updateQuery } from "@/lib/navigation";
import type { Task } from "@/lib/types";
import { useCompanyStore } from "@/stores/company/company-store";

import { ManagedWorkspace } from "./_components/managed-workspace";

const WORKSPACE_TABS = ["sessions", "tunnels", "credentials", "topology", "scope"] as const;

export default function IntranetPage() {
  const companyID = useCompanyStore((state) => state.companyId);
  const [requestedID, setRequestedID] = useQueryState("task", "");
  const [tab, setTab] = useQueryState("tab", "sessions", WORKSPACE_TABS);
  const [result, setResult] = React.useState<{ company: number | null; tasks: Task[] } | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [revision, setRevision] = React.useState(0);
  const previousCompany = React.useRef(companyID);
  React.useEffect(() => {
    let disposed = false;
    if (previousCompany.current !== companyID) {
      previousCompany.current = companyID;
      updateQuery({ task: null }, "replace");
    }
    setLoading(true); setResult(null); setError("");
    api.tasks(companyID).then((value) => {
      if (!disposed) { setResult({ company: companyID, tasks: value.tasks }); setLoading(false); }
    }).catch((reason) => {
      if (!disposed) { setError(reason instanceof Error ? reason.message : String(reason)); setLoading(false); }
    });
    return () => { disposed = true; };
  }, [companyID, revision]);
  // A company change suppresses the previous scope during the render itself,
  // before effects run, so an old actionable Shell workbench never flashes.
  const currentScope = result?.company === companyID;
  const tasks = currentScope && result ? result.tasks : [];
  const task = resolveWorkspaceTask(tasks, requestedID);
  React.useEffect(() => {
    if (!loading && !requestedID && task) updateQuery({ task: task.id }, "replace");
  }, [loading, requestedID, task]);
  const scope = React.useMemo(() => task ? { taskId: task.id, companyId: companyID } : null, [task?.id, companyID]);
  return <div className="flex min-h-0 flex-1 flex-col gap-4 p-4 lg:p-6">
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div><h1 className="font-semibold text-2xl">{t("Intranet workspace")}</h1><p className="mt-1 text-muted-foreground text-sm">{t("Target Shell sessions, managed tunnels, task credentials and host topology")}</p></div>
      <div className="flex flex-wrap items-center gap-2">
        <Label htmlFor="intranet-task">{t("Tasks")}</Label>
        <Select value={task?.id ?? ""} onValueChange={setRequestedID} disabled={loading || !currentScope || tasks.length === 0}>
          <SelectTrigger id="intranet-task" className="max-w-[min(24rem,70vw)]"><SelectValue placeholder={t("Select a task")} /></SelectTrigger>
          <SelectContent>{tasks.map((row) => <SelectItem key={row.id} value={row.id}>#{row.id} · {row.name || row.description}</SelectItem>)}</SelectContent>
        </Select>
        <Button variant="outline" size="icon" aria-label={t("Refresh")} disabled={loading} onClick={() => setRevision((value) => value + 1)}><RefreshCwIcon /></Button>
      </div>
    </div>
    {error && <p role="alert" className="text-destructive text-sm">{error}</p>}
    {(loading || !currentScope) && !error && <p role="status" className="text-muted-foreground text-sm">{t("Loading")}</p>}
    {!loading && currentScope && !error && !task && <div className="rounded-lg border p-4 text-sm"><p>{requestedID ? t("The selected task is not available in this company scope") : t("Create a task to open the intranet workspace")}</p>{requestedID && <Button className="mt-2" variant="outline" onClick={() => setRequestedID("")}>{t("Use the latest task")}</Button>}</div>}
    {!loading && currentScope && !error && task && scope && <>
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border bg-muted/30 px-3 py-2 text-sm" data-testid="intranet-task-scope">
        <span className="min-w-0 truncate">{t("Current task")}: <strong>#{task.id}</strong> · {task.name || task.description}</span>
        <Link prefetch={false} className="shrink-0 text-primary hover:underline" href={`/function/tasks/detail?id=${encodeURIComponent(task.id)}`}>{t("Task details and AI conversation")}</Link>
      </div>
      <ManagedWorkspace key={`${companyID ?? "all"}:${task.id}`} scope={scope} tab={tab} setTab={setTab} tasks={tasks} />
    </>}
  </div>;
}
