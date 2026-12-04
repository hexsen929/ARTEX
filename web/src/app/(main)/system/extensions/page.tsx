"use client";

import * as React from "react";
import Link from "next/link";
import { t } from "@/i18n";
import { http, api } from "@/lib/api";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { Agent } from "@/lib/types";

type Preset = { id: number; version: number; name: string; body: string };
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
type Expert = {
  key: string;
  name: string;
  description: string;
  prompt: string;
  tools: string[];
  skills: string[];
  dependencies?: ExpertDependencies;
};
type ExpertInstallResult = {
  existing?: boolean;
  enabled?: boolean;
  missing_tools?: string[];
  dependencies?: ExpertDependencies;
};
type ExpertRepairResult = {
  repaired_tools: string[];
  repaired_skills: string[];
  dependencies: ExpertDependencies;
};
type SkillHit = { skill: string; path: string; category: string; kind: string; snippet: string; score: number };
const empty = (): Preset => ({ id: 0, version: 0, name: "", body: "" });
const send = <T,>(path: string, method: string, value: unknown) =>
  http<T>(path, { method, body: JSON.stringify(value) });

function ExpertDependencyStatus({ dependencies }: { dependencies?: ExpertDependencies }) {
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

export default function Page() {
  const [experts, setExperts] = React.useState<Expert[]>([]);
  const [presets, setPresets] = React.useState<Preset[]>([]);
  const [roles, setRoles] = React.useState<Agent[]>([]);
  const [draft, setDraft] = React.useState<Preset>(empty);
  const [role, setRole] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [hits, setHits] = React.useState<SkillHit[]>([]);
  const [category, setCategory] = React.useState("");
  const [cleanup, setCleanup] = React.useState<{
    items: { key: string; label: string; hint: string; count: number; bytes: number }[];
    scan_token: string;
    total_count: number;
    total_bytes: number;
  } | null>(null);
  const [selectedCleanup, setSelectedCleanup] = React.useState<string[]>([]);
  const load = React.useCallback(async () => {
    const [e, p, a] = await Promise.all([
      http<{ items: Expert[] }>("/expert-templates"),
      http<{ items: Preset[] }>("/prompt-presets"),
      api.agents(),
    ]);
    setExperts(e.items);
    setPresets(p.items);
    setRoles(a);
  }, []);
  async function action(run: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await run();
    } catch (err) {
      setError(err instanceof Error ? t(err.message) : String(err));
    } finally {
      setBusy(false);
    }
  }
  React.useEffect(() => {
    void load().catch((err) => setError(String(err)));
  }, [load]);
  const installedExperts = roles.filter((item) => !item.builtin && experts.some((expert) => expert.key === item.key));
  const enabledExperts = installedExperts.filter((item) => item.enabled);
  return (
    <div className="space-y-4 p-4 lg:p-6">
      <h1 className="font-semibold text-2xl">{t("Expert roles and reusable prompts")}</h1>
      {error && (
        <p role="alert" className="text-destructive text-sm">
          {error}
        </p>
      )}
      <Card>
        <CardHeader>
          <CardTitle>{t("Expert role templates")}</CardTitle>
          <CardDescription>
            {t(
              "Install missing roles without overwriting existing roles, prompts, skills or permissions. Trigger definitions can be configured in native agent settings.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="space-y-2 rounded-md border p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="text-sm" data-testid="expert-enablement-status">
                {t("{enabled} of {installed} installed expert roles enabled", { enabled: enabledExperts.length, installed: installedExperts.length })}
              </p>
              <Button
                variant="outline"
                disabled={busy || enabledExperts.length === 0}
                data-testid="expert-disable-all"
                onClick={() => void action(async () => {
                  try {
                    await send("/expert-templates/disable", "POST", {});
                  } finally {
                    await load();
                  }
                  toast.success(t("All expert roles disabled"));
                })}
              >
                {t("Disable all expert roles")}
              </Button>
            </div>
            <p className="text-muted-foreground text-xs">
              {t("Disabled experts do not run. Prompts, bindings and history are kept; the Planner and Worker continue normally.")}
            </p>
          </div>
          {experts.map((row) => {
            const installed = roles.find((item) => item.key === row.key);
            return (
              <div className="space-y-2 rounded-md border p-3" key={row.key} data-testid={`expert-template-${row.key}`}>
                <div className="flex flex-wrap justify-between gap-2">
                  <div>
                    <h3 className="font-medium">{row.name}</h3>
                    <p className="text-muted-foreground text-sm">{row.description}</p>
                  </div>
                  <Button
                    disabled={busy}
                    variant="outline"
                    onClick={() =>
                      void action(async () => {
                        const result = await send<ExpertInstallResult>(
                          `/expert-templates/${row.key}/install`,
                          "POST",
                          {},
                        );
                        await load();
                        if (result.enabled === false) {
                          toast.warning(t("Role installed disabled; resolve its required dependencies before enabling it."));
                        } else {
                          toast.success(result.existing ? t("Existing role preserved") : t("Expert role installed"));
                        }
                        if (!result.dependencies && result.missing_tools?.length)
                          setError(t("Some role tools are not available yet") + ": " + result.missing_tools.join(", "));
                      })
                    }
                  >
                    {roles.some((a) => a.key === row.key) ? t("Keep existing role") : t("Install role")}
                  </Button>
                </div>
                {installed && !installed.builtin && (
                  <div className="flex flex-wrap items-center gap-2">
                    <Switch
                      id={`expert-enabled-${row.key}`}
                      data-testid={`expert-enabled-${row.key}`}
                      aria-label={t("Enable expert role: {name}", { name: row.name })}
                      checked={installed.enabled}
                      disabled={busy || (!installed.enabled && !row.dependencies?.ready)}
                      onCheckedChange={(enabled) => void action(async () => {
                        try {
                          await send(`/expert-templates/${row.key}/enabled`, "POST", { enabled });
                        } finally {
                          await load();
                        }
                        toast.success(enabled ? t("Expert role enabled") : t("Expert role disabled"));
                      })}
                    />
                    <Label htmlFor={`expert-enabled-${row.key}`}>{installed.enabled ? t("Enabled") : t("Disabled")}</Label>
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={busy}
                      data-testid={`expert-repair-${row.key}`}
                      onClick={() => void action(async () => {
                        let result: ExpertRepairResult;
                        try {
                          result = await send<ExpertRepairResult>(`/expert-templates/${row.key}/repair`, "POST", {});
                        } finally {
                          await load();
                        }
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
                )}
                <ExpertDependencyStatus dependencies={row.dependencies} />
                {installed?.enabled === false ? (
                  <p className="text-muted-foreground text-xs">{t("This role is disabled. Resolve dependencies and review its settings before enabling it.")}</p>
                ) : null}
                <details>
                  <summary className="cursor-pointer text-sm">{t("Template prompt and dependencies")}</summary>
                  <p className="my-2 text-xs">
                    {row.tools.join(", ")} · {row.skills.join(", ")}
                  </p>
                  <pre className="max-h-80 overflow-auto whitespace-pre-wrap break-words text-xs">{row.prompt}</pre>
                </details>
              </div>
            );
          })}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("Reusable prompt presets")}</CardTitle>
          <CardDescription>
            {t(
              "Applying a preset creates a native role prompt version. Review the current prompt before replacing or appending.",
            )}
            {" "}
            {t("Disabling experts does not undo an applied prompt preset. Restore the role's earlier prompt version if needed.")}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" onClick={() => setDraft(empty())}>
              {t("New preset")}
            </Button>
            {presets.map((row) => (
              <Button key={row.id} variant={draft.id === row.id ? "default" : "outline"} onClick={() => setDraft(row)}>
                {row.name} · {row.version}
              </Button>
            ))}
          </div>
          <fieldset disabled={busy} className="space-y-3">
            <Label htmlFor="preset-name">{t("Preset name")}</Label>
            <Input
              id="preset-name"
              maxLength={200}
              value={draft.name}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
            <Label htmlFor="preset-body">{t("Prompt text")}</Label>
            <Textarea
              id="preset-body"
              className="min-h-64 font-mono text-sm"
              value={draft.body}
              onChange={(e) => setDraft({ ...draft, body: e.target.value })}
            />
            <div className="flex flex-wrap gap-2">
              <Button
                disabled={!draft.name.trim()}
                onClick={() =>
                  void action(async () => {
                    setDraft(
                      await send<Preset>(
                        draft.id ? `/prompt-presets/${draft.id}` : "/prompt-presets",
                        draft.id ? "PUT" : "POST",
                        draft,
                      ),
                    );
                    await load();
                  })
                }
              >
                {t("Save")}
              </Button>
              {draft.id > 0 && (
                <Button
                  variant="destructive"
                  onClick={() => {
                    if (window.confirm(t("Delete this prompt preset?")))
                      void action(async () => {
                        await http(`/prompt-presets/${draft.id}?version=${draft.version}`, { method: "DELETE" });
                        setDraft(empty());
                        await load();
                      });
                  }}
                >
                  {t("Delete")}
                </Button>
              )}
            </div>
            <Label htmlFor="preset-role">{t("Target role")}</Label>
            <Select value={role} onValueChange={setRole}>
              <SelectTrigger id="preset-role">
                <SelectValue placeholder={t("Select role")} />
              </SelectTrigger>
              <SelectContent>
                {roles.map((row) => (
                  <SelectItem key={row.key} value={row.key}>
                    {row.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <div className="flex flex-wrap gap-2">
              {[true, false].map((append) => (
                <Button
                  key={String(append)}
                  disabled={!role || !draft.id}
                  variant="outline"
                  onClick={() =>
                    void action(async () => {
                      const current = await http<{ prompt_id: number | null; prompt: string }>(
                        `/prompt-presets/role/${role}`,
                      );
                      if (
                        !window.confirm(
                          t("Apply preset to the selected role?") + "\n\n" + current.prompt.slice(0, 1200),
                        )
                      )
                        return;
                      await send(`/prompt-presets/${draft.id}/apply`, "POST", {
                        version: draft.version,
                        agent_key: role,
                        expected_prompt_id: current.prompt_id,
                        append,
                      });
                      toast.success(t("Role prompt version saved"));
                    })
                  }
                >
                  {append ? t("Append preset to role prompt") : t("Replace role prompt with preset")}
                </Button>
              ))}
            </div>
          </fieldset>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("Skill full-text search")}</CardTitle>
          <CardDescription>
            {t(
              "Index local Markdown skills and references. Manual categories survive reindexing; symlinks and dependency directories are excluded.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <form
            className="flex gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              void action(async () => {
                const r = await http<{ hits: SkillHit[] }>(`/skills/search?q=${encodeURIComponent(query)}`);
                setHits(r.hits);
              });
            }}
          >
            <Input aria-label={t("Skill query")} value={query} onChange={(e) => setQuery(e.target.value)} />
            <Button disabled={busy || !query.trim()}>{t("Search")}</Button>
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={() =>
                void action(async () => {
                  const r = await send<{ indexed: number }>("/skills/reindex", "POST", {});
                  toast.success(t("Indexed {count} skill documents", { count: r.indexed }));
                })
              }
            >
              {t("Reindex skills")}
            </Button>
          </form>
          <div>
            <Label htmlFor="skill-category">{t("Manual skill category")}</Label>
            <Input id="skill-category" maxLength={100} value={category} onChange={(e) => setCategory(e.target.value)} />
          </div>
          {hits.map((row) => (
            <div key={row.path} className="space-y-2 rounded-md border p-3">
              <Link className="font-medium hover:underline" href="/system/skills">
                {row.skill}
              </Link>
              <p className="text-muted-foreground text-xs">
                {row.path} · {row.category}
              </p>
              <pre className="whitespace-pre-wrap break-words text-sm">{row.snippet}</pre>
              <Button
                size="sm"
                variant="outline"
                disabled={busy || !category.trim()}
                onClick={() =>
                  void action(async () => {
                    await send(`/skills/${encodeURIComponent(row.skill)}/category`, "PUT", { category });
                    setHits((items) => items.map((item) => (item.skill === row.skill ? { ...item, category } : item)));
                  })
                }
              >
                {t("Set category")}
              </Button>
            </div>
          ))}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("Managed residue cleanup")}</CardTitle>
          <CardDescription>
            {t(
              "Scan orphan task and conversation files, then explicitly select categories. Active records, symlinks, changed files and open files are retained.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <Button
            variant="outline"
            disabled={busy}
            onClick={() =>
              void action(async () => {
                setCleanup(await http("/maintenance/cleanup"));
                setSelectedCleanup([]);
              })
            }
          >
            {t("Scan managed residues")}
          </Button>
          {cleanup && (
            <>
              <p className="text-sm">
                {t("{count} cleanup candidates", { count: cleanup.total_count })} ·{" "}
                {cleanup.total_bytes.toLocaleString()} B
              </p>
              {cleanup.items.map((row) => (
                <label key={row.key} className="flex items-start gap-3 rounded-md border p-3">
                  <input
                    type="checkbox"
                    disabled={busy || row.count === 0}
                    checked={selectedCleanup.includes(row.key)}
                    onChange={(event) =>
                      setSelectedCleanup(
                        event.target.checked
                          ? [...selectedCleanup, row.key]
                          : selectedCleanup.filter((key) => key !== row.key),
                      )
                    }
                  />
                  <span className="text-sm">
                    {t(row.label)} · {row.count} · {row.bytes.toLocaleString()} B
                    <span className="block text-muted-foreground text-xs">{t(row.hint)}</span>
                  </span>
                </label>
              ))}
              <Button
                variant="destructive"
                disabled={busy || selectedCleanup.length === 0}
                onClick={() => {
                  if (window.confirm(t("Delete the selected managed residues?")))
                    void action(async () => {
                      await send("/maintenance/cleanup", "POST", {
                        keys: selectedCleanup,
                        scan_token: cleanup.scan_token,
                      });
                      setCleanup(null);
                      setSelectedCleanup([]);
                      toast.success(t("Managed residues removed"));
                    });
                }}
              >
                {t("Remove selected residues")}
              </Button>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
