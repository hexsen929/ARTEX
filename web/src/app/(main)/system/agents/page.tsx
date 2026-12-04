"use client";

import * as React from "react";
import { toast } from "sonner";
import { Bot, PlusIcon, Trash2Icon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { AgentEditor } from "@/components/agent-editor";
import { t } from "@/i18n";
import { agentDisplayName, agentDisplayDescription } from "@/lib/agent-display";
import { api, http } from "@/lib/api";
import { AgentExpertControls, type ExpertRole, type AgentAction } from "@/components/agent-expert-controls";
import type { Agent } from "@/lib/types";

// AgentGridCard is one clickable tile opening the agent's editor drawer. Custom
// (non-builtin) agents get a delete button.
function AgentGridCard({
  agent,
  onOpen,
  onDeleted,
  expert,
  busy,
  action,
}: {
  agent: Agent;
  onOpen: () => void;
  onDeleted: () => void;
  expert?: ExpertRole;
  busy: boolean;
  action: AgentAction;
}) {
  async function del() {
    try {
      await api.deleteAgent(agent.key);
      toast.success(t('Agent "{name}" deleted', { name: agentDisplayName(agent) }));
      onDeleted();
    } catch (e) {
      toast.error(t("Delete failed: {error}", { error: (e as Error).message }));
    }
  }
  return (
    <div data-testid={`agent-card-${agent.key}`} className="hover:border-primary/50 group relative flex min-w-0 flex-col gap-2 rounded-lg border p-4 transition-colors">
      <button type="button" onClick={onOpen} className="flex min-w-0 flex-col gap-2 text-left">
        <div className="flex flex-wrap items-center gap-2">
          <Bot className="text-muted-foreground size-4" />
          <span className="text-sm font-medium">{agentDisplayName(agent)}</span>
          <span className="text-muted-foreground font-mono text-xs">{agent.key}</span>
          {agent.builtin ? (
            <Badge variant="secondary" className="px-1.5 py-0 text-[10px]">
              {t("Built-in")}
            </Badge>
          ) : (
            <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
              {t("Custom")}
            </Badge>
          )}
          {!agent.enabled && (
            <Badge variant="outline" className="text-destructive px-1.5 py-0 text-[10px]">
              {t("Disabled")}
            </Badge>
          )}
        </div>
        <p className="text-muted-foreground line-clamp-2 min-h-8 text-xs">
          {agentDisplayDescription(agent) || t("(no description)")}
        </p>
        <div className="text-muted-foreground flex flex-wrap gap-1.5 text-[10px]">
          <span className="rounded border px-1.5 py-0.5">MCP {agent.mcp_count ?? 0}</span>
          <span className="rounded border px-1.5 py-0.5">{t("Skill {count}", { count: agent.skill_count ?? 0 })}</span>
          <span className="rounded border px-1.5 py-0.5">{t("Tools {count}", { count: agent.tool_count ?? 0 })}</span>
        </div>
      </button>
      {expert && !agent.builtin && <AgentExpertControls agent={agent} expert={expert} busy={busy} action={action} />}
      {!agent.builtin && (
        <AlertDialog>
          <AlertDialogTrigger asChild>
            <Button
              variant="ghost"
              size="icon-sm"
              className="text-muted-foreground hover:text-destructive absolute top-2 right-2 opacity-0 transition-opacity group-hover:opacity-100"
              aria-label={t("Delete agent")}
            >
              <Trash2Icon className="size-3.5" />
            </Button>
          </AlertDialogTrigger>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>{t('Delete agent "{name}"?', { name: agentDisplayName(agent) })}</AlertDialogTitle>
              <AlertDialogDescription>
                {t("This also deletes its prompt, variables, visibility and tool bindings. This action cannot be undone.")}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t("Cancel")}</AlertDialogCancel>
              <AlertDialogAction onClick={del}>{t("Delete")}</AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
    </div>
  );
}

function CreateAgentDialog({ onCreated }: { onCreated: (key: string) => void }) {
  const [open, setOpen] = React.useState(false);
  const [key, setKey] = React.useState("");
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [busy, setBusy] = React.useState(false);

  async function create() {
    setBusy(true);
    try {
      const a = await api.createAgent(key.trim(), name.trim(), description.trim());
      toast.success(t('Agent "{name}" created', { name: a.name }));
      setOpen(false);
      setKey("");
      setName("");
      setDescription("");
      onCreated(a.key);
    } catch (e) {
      toast.error(t("Create failed: {error}", { error: (e as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  const keyOk = /^[a-z][a-z0-9_]*$/.test(key.trim());
  const canCreate = keyOk && name.trim().length > 0 && !busy;

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm">
          <PlusIcon /> {t("Create agent")}
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("Create custom agent")}</DialogTitle>
          <DialogDescription>
            {t(
              "Create a conversational assistant. The key is the internal identifier and cannot change after creation; the name and description are for identification.",
            )}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-4 py-2">
          <div className="grid gap-1.5">
            <Label htmlFor="agent-key">{t("Key")}</Label>
            <Input
              id="agent-key"
              placeholder={t("e.g. research_helper")}
              value={key}
              onChange={(e) => setKey(e.target.value)}
              className="font-mono"
            />
            {key.length > 0 && !keyOk && (
              <span className="text-destructive text-xs">
                {t("Must start with a lowercase letter; only lowercase letters/digits/underscores")}
              </span>
            )}
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="agent-name">{t("Name")}</Label>
            <Input
              id="agent-name"
              placeholder={t("e.g. Research assistant")}
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="agent-desc">{t("Description")}</Label>
            <Textarea
              id="agent-desc"
              placeholder={t("One line on what this agent does")}
              rows={2}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </div>
        </div>
        <DialogFooter>
          <Button onClick={create} disabled={!canCreate}>
            {t("Create")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export default function AgentsPage() {
  const [agents, setAgents] = React.useState<Agent[]>([]);
  const [editKey, setEditKey] = React.useState<string | null>(null);

  const [experts, setExperts] = React.useState<ExpertRole[]>([]);
  const [error, setError] = React.useState("");
  const [busy, setBusy] = React.useState(false);

  const reload = React.useCallback(async () => {
    const [agentsResult, expertsResult] = await Promise.allSettled([
      api.agents(),
      http<{ items: ExpertRole[] }>("/expert-templates"),
    ]);
    const errors: string[] = [];
    if (agentsResult.status === "fulfilled") setAgents(agentsResult.value);
    else errors.push(String(agentsResult.reason));
    if (expertsResult.status === "fulfilled") setExperts(expertsResult.value.items ?? []);
    else {
      setExperts([]);
      errors.push(String(expertsResult.reason));
    }
    setError(errors.join(" · "));
  }, []);
  React.useEffect(() => {
    void reload();
  }, [reload]);

  const action: AgentAction = async (run) => {
    setBusy(true);
    try {
      await run();
    } catch (err) {
      toast.error(err instanceof Error ? t(err.message) : String(err));
    } finally {
      await reload();
      setBusy(false);
    }
  };
  const installedExperts = agents.filter((agent) => !agent.builtin && experts.some((expert) => expert.key === agent.key));
  const enabledExperts = installedExperts.filter((agent) => agent.enabled);

  const editing = agents.find((a) => a.key === editKey) ?? null;

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">{t("Agent")}</h1>
          <p className="text-muted-foreground text-sm">
            {t("Prompts/configs for built-in agents, plus creating and managing custom conversational agents")}
          </p>
        </div>
        <CreateAgentDialog
          onCreated={(key) => {
            reload();
            setEditKey(key);
          }}
        />
      </div>

      {error && <p role="alert" className="text-destructive text-sm">{error}</p>}
      <Card>
        <CardHeader>
          <CardTitle>{t("Agent list")}</CardTitle>
          <CardDescription>{t("{count} total", { count: agents.length })}</CardDescription>
          {installedExperts.length > 0 && (
            <div className="space-y-2 pt-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p className="text-sm" data-testid="expert-enablement-status">
                  {t("{enabled} of {installed} installed expert roles enabled", { enabled: enabledExperts.length, installed: installedExperts.length })}
                </p>
                <Button
                  variant="outline"
                  disabled={busy || enabledExperts.length === 0}
                  data-testid="expert-disable-all"
                  onClick={() => void action(async () => {
                    await http("/expert-templates/disable", { method: "POST", body: JSON.stringify({}) });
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
          )}
        </CardHeader>
        <CardContent>
          {agents.length === 0 ? (
            <p className="text-muted-foreground py-6 text-center text-sm">{t("(no agents)")}</p>
          ) : (
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {agents.map((a) => (
                <AgentGridCard key={a.key} agent={a} onOpen={() => setEditKey(a.key)} onDeleted={reload}
                  expert={experts.find((expert) => expert.key === a.key)} busy={busy} action={action} />
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      <Sheet open={!!editing} onOpenChange={(o) => !o && setEditKey(null)}>
        <SheetContent
          side="right"
          className="flex flex-col gap-0 p-0 data-[side=right]:w-full data-[side=right]:sm:max-w-3xl"
        >
          {editing && (
            <>
              <SheetHeader className="px-4">
                <SheetTitle className="flex items-center gap-2">
                  {agentDisplayName(editing)}
                  <span className="text-muted-foreground font-mono text-xs">{editing.key}</span>
                  {!editing.builtin && (
                    <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
                      {t("Custom")}
                    </Badge>
                  )}
                </SheetTitle>
                <SheetDescription>
                  {agentDisplayDescription(editing) || t("Prompt, config, visible resources and tool bindings")}
                </SheetDescription>
              </SheetHeader>
              <AgentEditor agentKey={editing.key} onSaved={reload} />
            </>
          )}
        </SheetContent>
      </Sheet>
    </div>
  );
}
