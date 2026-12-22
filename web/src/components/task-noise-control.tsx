"use client";
import * as React from "react";

import { toast } from "sonner";

import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { Task } from "@/lib/types";

const taskNoiseOptions = [
  { value: 0, label: t("Global profile") },
  { value: 1, label: t("L1 · Low") },
  { value: 2, label: t("L2 · Medium") },
  { value: 3, label: t("L3 · High") },
] as const;

export function TaskNoiseControl({ task, onUpdated }: { task: Task; onUpdated?: () => void }) {
  const [saving, setSaving] = React.useState(false);
  const [value, setValue] = React.useState(task.ext_noise_level ?? 0);
  React.useEffect(() => setValue(task.ext_noise_level ?? 0), [task.ext_noise_level]);

  const save = async (raw: string) => {
    const next = Number(raw);
    if (!Number.isInteger(next) || next < 0 || next > 3 || next === value || saving) return;
    setSaving(true);
    try {
      await api.updateTask(task.id, { ext_noise_level: next as 0 | 1 | 2 | 3 });
      toast.success(t("Task risk level set to {level}", { level: taskNoiseOptions[next].label }));
      setValue(next as 0 | 1 | 2 | 3);
      onUpdated?.();
    } catch (error) {
      toast.error(t("Could not update task risk level: {error}", { error: (error as Error).message }));
    } finally {
      setSaving(false);
    }
  };

  return (
    <label className="inline-flex items-center gap-1.5">
      <span className="sr-only">{t("Task risk level")}</span>
      <select
        aria-label={t("Task risk level")}
        className="h-8 max-w-28 rounded-md border border-input bg-background px-2 text-xs shadow-xs outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50 sm:max-w-none"
        value={value}
        disabled={saving}
        onChange={(event) => void save(event.target.value)}
        title={t(
          "Task risk help: Global follows System Settings → Target noise (Off maps to L1, Quiet L1, Balanced L2, Aggressive L3). This sets HTTP pacing and the action threshold. L1 permits read-only-looking HTTP calls, L2 permits state-changing HTTP methods and automated discovery, and L3 permits high-intensity operations. Calls above the selected level need approval. The threshold applies to platform HTTP and rendered custom tools. Target-scope approvals and proxy requirements still apply. Direct Bash and scanner actions are not governed by this threshold.",
        )}
      >
        {taskNoiseOptions.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
    </label>
  );
}
