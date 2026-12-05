"use client";

import * as React from "react";

import { t } from "@/i18n";
import { api } from "@/lib/api";
import { setVisibleInterval } from "@/lib/polling";
import type { TaskLLMResolution, TaskLLMResolutions } from "@/lib/types";

function sourceLabel(source: TaskLLMResolution["source"]) {
  switch (source) {
    case "task_role": return t("Task role override");
    case "agent_binding": return t("Follow Agent settings");
    case "task_chain": return t("Task LLM config chain");
    case "environment": return t("Environment configuration");
    default: return t("Global active profile");
  }
}

// Mounted only while editing. These are the server's saved selections, not the
// unsaved editor draft; resolving a profile does not test its network health.
export function TaskEffectiveModels({ taskId }: { taskId: string }) {
  const [models, setModels] = React.useState<TaskLLMResolutions | null>(null);
  const [failed, setFailed] = React.useState(false);
  React.useEffect(() => {
    let alive = true;
    let loading = false;
    const load = async () => {
      if (loading) return;
      loading = true;
      try {
        const next = await api.taskLLMResolution(taskId);
        if (alive) {
          if (!next.worker || !next.planner || !next.mainagent) throw new Error("Incomplete model resolution");
          setModels(next);
          setFailed(false);
        }
      } catch {
        if (alive) {
          setModels(null);
          setFailed(true);
        }
      } finally {
        loading = false;
      }
    };
    setModels(null);
    setFailed(false);
    void load();
    const stop = setVisibleInterval(load, 5000);
    return () => { alive = false; stop(); };
  }, [taskId]);

  const roles = [
    { key: "worker", label: t("Worker") },
    { key: "planner", label: t("Planner") },
    { key: "mainagent", label: t("Main agent") },
  ] as const;
  return (
    <div className="flex flex-col gap-2 rounded-lg border p-3" data-testid="task-effective-models">
      <p className="font-medium text-sm">{t("Current effective models")}</p>
      {failed ? <p role="status" className="text-amber-600 text-xs">{t("Could not load effective models")}</p> : !models ? (
        <p role="status" className="text-muted-foreground text-xs">{t("Loading effective models")}</p>
      ) : (
        <dl className="flex flex-col gap-2 text-xs">
          {roles.map(({ key, label }) => {
            const model = models[key];
            return (
              <div key={key} className="grid grid-cols-[5rem_minmax(0,1fr)] gap-2" data-testid={`task-effective-model-${key}`}>
                <dt>{label}</dt>
                <dd className="min-w-0 break-words">
                  <div>{model.model || t("Unavailable model")}</div>
                  <div className="text-muted-foreground">{model.name}</div>
                  <div className="text-muted-foreground">{sourceLabel(model.source)}</div>
                  {!model.available && <div className="text-amber-600">{t("Unavailable model")}</div>}
                </dd>
              </div>
            );
          })}
        </dl>
      )}
      <p className="text-muted-foreground text-xs">{t("Saved selections are shown here. Save edits below to apply them to future calls.")}</p>
    </div>
  );
}
