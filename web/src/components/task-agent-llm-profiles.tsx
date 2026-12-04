"use client";

import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { t } from "@/i18n";
import type { LLMProfile, TaskAgentLLMProfiles } from "@/lib/types";

export function TaskAgentLLMProfilesControl({ profiles, value, onChange, disabled }: {
  profiles: LLMProfile[];
  value: TaskAgentLLMProfiles;
  onChange: (value: TaskAgentLLMProfiles) => void;
  disabled?: boolean;
}) {
  const roles = [
    { key: "worker", label: t("Worker") },
    { key: "planner", label: t("Planner") },
    { key: "mainagent", label: t("Main agent") },
  ] as const;
  return (
    <fieldset className="flex min-w-0 flex-col gap-3 rounded-lg border p-3" disabled={disabled}>
      <legend className="px-1 font-medium text-sm">{t("Models for this task")}</legend>
      <p className="text-muted-foreground text-xs">
        {t("Choose a model for each role in this task. Agent settings remain the default for other tasks.")}
      </p>
      {roles.map(({ key, label }) => {
        const selected = value[key];
        const missing = selected != null && selected > 0 && !profiles.some((p) => Number(p.id) === selected);
        return (
          <div key={key} className="grid min-w-0 grid-cols-[5rem_minmax(0,1fr)] items-center gap-2">
            <Label htmlFor={`task-agent-llm-${key}`}>{label}</Label>
            <Select disabled={disabled} value={selected == null ? "inherit" : String(selected)} onValueChange={(next) => {
              const updated = { ...value };
              if (next === "inherit") delete updated[key];
              else updated[key] = Number(next);
              onChange(updated);
            }}>
              <SelectTrigger id={`task-agent-llm-${key}`} className="w-full min-w-0" aria-label={t("Model for {role}", { role: label })}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent position="popper" className="max-w-[calc(100vw-2rem)]">
                <SelectItem value="inherit">{t("Follow Agent settings")}</SelectItem>
                <SelectItem value="0">{t("Use task LLM chain")}</SelectItem>
                {missing && <SelectItem value={String(selected)}>{t("Unavailable profile #{id}", { id: selected })}</SelectItem>}
                {profiles.map((profile) => <SelectItem key={profile.id} value={profile.id}>{profile.name} · {profile.model}</SelectItem>)}
              </SelectContent>
            </Select>
          </div>
        );
      })}
    </fieldset>
  );
}
