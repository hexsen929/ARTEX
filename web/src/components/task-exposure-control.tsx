"use client";
import * as React from "react";
import { ShieldAlert } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import type { Task } from "@/lib/types";
import { t } from "@/i18n";

const choices = [
  { value: "inherit", label: t("Follow global egress policy") },
  { value: "direct", label: t("Direct connection allowed") },
  { value: "prefer_proxy", label: t("Prefer proxy, ask before direct") },
  { value: "require_proxy", label: t("Proxy required, block direct") },
] as const;
type Mode = (typeof choices)[number]["value"];
type Route = { mode: string; address?: string; error?: string };

export function TaskExposureControl({ task }: { task: Task }) {
  const [mode, setMode] = React.useState<Mode>("inherit");
  const [route, setRoute] = React.useState<Route | null>(null);
  const [busy, setBusy] = React.useState(false);
  const load = React.useCallback(async () => {
    try {
      const result = await api.taskExecutionPolicy(task.id);
      setMode(result.policy.exposure_mode as Mode);
      setRoute(result.route);
    } catch (error) {
      toast.error(t("Could not load task egress policy: {error}", { error: (error as Error).message }));
    }
  }, [task.id]);
  React.useEffect(() => { void load(); }, [load]);
  const save = async (next: Mode) => {
    if (next === mode || busy) return;
    setBusy(true);
    try {
      await api.updateTaskExecutionPolicy(task.id, next);
      setMode(next);
      toast.success(t("Task egress policy updated"));
      void load();
    } catch (error) {
      toast.error(t("Could not update task egress policy: {error}", { error: (error as Error).message }));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="inline-flex min-w-0 items-center gap-1.5" title={route?.error ?? route?.address ?? route?.mode}>
      <ShieldAlert aria-hidden="true" className="size-3.5 text-muted-foreground" />
      <select aria-label={t("Task egress policy")} value={mode} disabled={busy} onChange={(event) => void save(event.target.value as Mode)} className="h-8 max-w-44 rounded-md border border-input bg-background px-2 text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50">
        {choices.map((choice) => <option key={choice.value} value={choice.value}>{choice.label}</option>)}
      </select>
      {route?.mode === "direct" && <span className="text-[10px] text-amber-600">{t("Direct route")}</span>}
      {route?.mode === "blocked" && <span className="text-[10px] text-destructive">{t("Egress blocked")}</span>}
    </div>
  );
}
