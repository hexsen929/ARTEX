"use client";

import Link from "next/link";
import { toast } from "sonner";
import { t } from "@/i18n";
import { http } from "@/lib/api";
import type { Agent } from "@/lib/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";

type ExpertDependencies = {
  ready: boolean;
  missing_tools: string[];
  disabled_tools: string[];
  unavailable_runtime_tools: string[];
  unbound_tools: string[];
  missing_skills: string[];
  unbound_skills: string[];
  optional_unavailable_tools: string[];
};

// Templates supply dependency diagnostics only. The native AgentEditor owns
// the saved configuration and current prompt for every installed role.
export type ExpertRole = { key: string; dependencies?: ExpertDependencies };
export type AgentAction = (run: () => Promise<void>) => Promise<void>;

export function ExpertDependencyStatus({ dependencies }: { dependencies?: ExpertDependencies }) {
  if (!dependencies) return null;
  const groups = [
    { key: "missing", label: t("Missing tools"), values: dependencies.missing_tools },
    { key: "disabled", label: t("Disabled tools"), values: dependencies.disabled_tools },
    { key: "runtime", label: t("No callable implementation"), values: dependencies.unavailable_runtime_tools },
    { key: "bindings", label: t("Tools not bound to role"), values: dependencies.unbound_tools },
    { key: "skills", label: t("Missing skills"), values: dependencies.missing_skills },
    { key: "skill-bindings", label: t("Skills not bound to role"), values: dependencies.unbound_skills },
    { key: "optional", label: t("Optional tools unavailable"), values: dependencies.optional_unavailable_tools },
  ];
  return (
    <div className="space-y-1 text-xs">
      <Badge variant={dependencies.ready ? "secondary" : "destructive"}>
        {dependencies.ready ? t("Dependencies ready") : t("Required dependencies unavailable")}
      </Badge>
      {groups.filter((group) => group.values?.length).map((group) => (
        <p key={group.key} className="break-words text-muted-foreground">
          <span className="font-medium">{group.label}: </span>
          <code>{group.values.join(", ")}</code>
        </p>
      ))}
      {!dependencies.ready && (
        <div className="space-y-1">
          <p className="text-muted-foreground">
            {t("Repair bindings adds available template tools and skills to this role. Disabled tools and missing implementations or files must be resolved separately.")}
          </p>
          <div className="flex flex-wrap gap-3">
            {(dependencies.missing_tools?.length || dependencies.disabled_tools?.length || dependencies.unavailable_runtime_tools?.length || dependencies.unbound_tools?.length) ? (
              <Link href="/system/tools/" className="underline underline-offset-2">{t("Open tool settings")}</Link>
            ) : null}
            {(dependencies.missing_skills?.length || dependencies.unbound_skills?.length) ? (
              <Link href="/system/skills/" className="underline underline-offset-2">{t("Open skill settings")}</Link>
            ) : null}
          </div>
        </div>
      )}
    </div>
  );
}

export function AgentExpertControls({ agent, expert, busy, action }: {
  agent: Agent;
  expert: ExpertRole;
  busy: boolean;
  action: AgentAction;
}) {
  return (
    <div className="space-y-2 border-t pt-3">
      <div className="flex flex-wrap items-center gap-2">
        <Switch
          id={`expert-enabled-${agent.key}`}
          data-testid={`expert-enabled-${agent.key}`}
          aria-label={t("Enable expert role: {name}", { name: agent.name })}
          checked={agent.enabled}
          disabled={busy || (!agent.enabled && !expert.dependencies?.ready)}
          onCheckedChange={(enabled) => void action(async () => {
            await http(`/expert-templates/${agent.key}/enabled`, {
              method: "POST", body: JSON.stringify({ enabled }),
            });
            toast.success(enabled ? t("Expert role enabled") : t("Expert role disabled"));
          })}
        />
        <Label htmlFor={`expert-enabled-${agent.key}`}>{agent.enabled ? t("Enabled") : t("Disabled")}</Label>
        <Button
          variant="outline"
          size="sm"
          disabled={busy}
          data-testid={`expert-repair-${agent.key}`}
          onClick={() => void action(async () => {
            const result = await http<{ dependencies: ExpertDependencies }>(`/expert-templates/${agent.key}/repair`, {
              method: "POST", body: JSON.stringify({}),
            });
            if (result.dependencies.ready) {
              toast.success(t("Role bindings repaired. Review its settings before enabling it."));
            } else {
              toast.warning(t("Available role bindings repaired; other required dependencies remain unavailable."));
            }
          })}
        >
          {t("Repair bindings")}
        </Button>
      </div>
      <ExpertDependencyStatus dependencies={expert.dependencies} />
    </div>
  );
}
