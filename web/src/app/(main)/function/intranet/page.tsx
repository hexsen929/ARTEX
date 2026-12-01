"use client";

import * as React from "react";

import Link from "next/link";

import { RefreshCwIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { resolveWorkspaceTask } from "@/lib/intranet-workspace";
import { updateQuery } from "@/lib/navigation";
import type { Task } from "@/lib/types";
import { useCompanyStore } from "@/stores/company/company-store";

import { AssetsTab } from "../tasks/detail/_tabs/assets-tab";
import { GraphTab } from "../tasks/detail/_tabs/graph-tab";
import { SessionsTab } from "../tasks/detail/_tabs/sessions-tab";

const WORKSPACE_TABS = ["sessions", "assets", "graph"] as const;

export default function IntranetPage() {
  const companyID = useCompanyStore((state) => state.companyId);
  const [requestedID, setRequestedID] = useQueryState("task", "");
  const [tab, setTab] = useQueryState("tab", "sessions", WORKSPACE_TABS);
  const [tasks, setTasks] = React.useState<Task[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [revision, setRevision] = React.useState(0);
  const previousCompany = React.useRef(companyID);
  React.useEffect(() => {
    let disposed = false;
    if (previousCompany.current !== companyID) {
      // A company switch starts a new explicit task scope. Do not leave an old
      // company's session tree mounted while its replacement list is loading.
      previousCompany.current = companyID;
      updateQuery({ task: null }, "replace");
    }
    setLoading(true);
    setTasks([]);
    setError("");
    api.tasks(companyID).then((result) => {
      if (disposed) return;
      setTasks(result.tasks);
      setLoading(false);
    }).catch((reason) => {
      if (disposed) return;
      setError(reason instanceof Error ? reason.message : String(reason));
      setLoading(false);
    });
    return () => { disposed = true; };
  }, [companyID, revision]);
  const task = resolveWorkspaceTask(tasks, requestedID);
  React.useEffect(() => {
    if (!loading && !requestedID && task) {
      // Pin the initial default in the URL. A later task creation or refresh
      // must not silently redirect an operator's live conversation to it.
      updateQuery({ task: task.id }, "replace");
    }
  }, [loading, requestedID, task]);
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 p-4 lg:p-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div><h1 className="font-semibold text-2xl">{t("Intranet workspace")}</h1><p className="mt-1 text-muted-foreground text-sm">{t("Task-scoped sessions, assets and exploration graph")}</p></div>
        <div className="flex flex-wrap items-center gap-2">
          <Label htmlFor="intranet-task">{t("Tasks")}</Label>
          <Select value={task?.id ?? ""} onValueChange={setRequestedID} disabled={loading || tasks.length === 0}>
            <SelectTrigger id="intranet-task" className="max-w-[min(24rem,70vw)]"><SelectValue placeholder={t("Select a task")} /></SelectTrigger>
            <SelectContent>{tasks.map((row) => <SelectItem key={row.id} value={row.id}>#{row.id} · {row.name || row.description}</SelectItem>)}</SelectContent>
          </Select>
          <Button variant="outline" size="icon" aria-label={t("Refresh")} disabled={loading} onClick={() => setRevision((current) => current + 1)}><RefreshCwIcon className="size-4" /></Button>
        </div>
      </div>
      {error && <p role="alert" className="text-destructive text-sm">{error}</p>}
      {loading && <p role="status" className="text-muted-foreground text-sm">{t("Loading")}</p>}
      {!loading && !error && !task && <div className="rounded-lg border p-4 text-sm"><p>{requestedID ? t("The selected task is not available in this company scope") : t("Create a task to open the intranet workspace")}</p>{requestedID && <Button className="mt-2" variant="outline" onClick={() => setRequestedID("")}>{t("Use the latest task")}</Button>}</div>}
      {!loading && !error && task && <>
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border bg-muted/30 px-3 py-2 text-sm" data-testid="intranet-task-scope">
          <span className="min-w-0 truncate">{t("Current task")}: <strong>#{task.id}</strong> · {task.name || task.description}</span>
          <Link prefetch={false} className="shrink-0 text-primary hover:underline" href={`/function/tasks/detail?id=${encodeURIComponent(task.id)}`}>{t("Open task details")}</Link>
        </div>
        <Tabs value={tab} onValueChange={setTab} className="min-h-0 flex-1">
          <TabsList><TabsTrigger value="sessions">{t("Sessions")}</TabsTrigger><TabsTrigger value="assets">{t("Test assets")}</TabsTrigger><TabsTrigger value="graph">{t("Exploration graph")}</TabsTrigger></TabsList>
          <TabsContent value="sessions" className="min-h-0"><SessionsTab key={`sessions-${task.id}`} taskId={task.id} taskPaused={task.status === "paused"} /></TabsContent>
          <TabsContent value="assets"><AssetsTab key={`assets-${task.id}`} taskId={task.id} /></TabsContent>
          <TabsContent value="graph"><GraphTab key={`graph-${task.id}`} taskId={task.id} /></TabsContent>
        </Tabs>
      </>}
    </div>
  );
}
