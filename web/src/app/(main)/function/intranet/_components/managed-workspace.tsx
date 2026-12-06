"use client";

import * as React from "react";
import { Loader2Icon, RefreshCwIcon, TerminalIcon, UnplugIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { SecretValue } from "@/components/secret-value";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { intranetAPI, type IntranetScope, type IntranetTunnel, type IntranetTopology, type ShellSession } from "@/lib/intranet-api";
import { setVisibleInterval } from "@/lib/polling";

import { SessionWorkbench } from "./session-workbench";
import { TaskEgress } from "./task-egress";
import { CredentialInventory } from "./credential-inventory";
import { ScopeSuggestions } from "./scope-suggestions";
import { SessionHandoff, type HandoffTaskChoice } from "./session-handoff";

type Resource<T> = { loading: boolean; value: T; error: string };
function useResource<T>(read: (signal: AbortSignal) => Promise<T>, initial: T) {
  const [state, setState] = React.useState<Resource<T>>({ loading: true, value: initial, error: "" });
  const [revision, refresh] = React.useReducer((value: number) => value + 1, 0);
  React.useEffect(() => {
    const controller = new AbortController();
    let request = 0;
    async function load() {
      const sequence = ++request;
      setState((current) => ({ ...current, loading: true }));
      try {
        const value = await read(controller.signal);
        if (!controller.signal.aborted && sequence === request) setState({ loading: false, value, error: "" });
      } catch (reason) {
        if (!controller.signal.aborted && sequence === request) setState((current) => ({ ...current, loading: false, error: reason instanceof Error ? reason.message : String(reason) }));
      }
    }
    void load();
    const stop = setVisibleInterval(() => { void load(); }, 10000);
    return () => { controller.abort(); stop(); };
  }, [read, revision]);
  return [state, refresh] as const;
}
function timestamp(value?: string) {
  return value && !value.startsWith("0001-") ? new Date(value).toLocaleString() : "—";
}
function Status({ value }: { value: string }) {
  const labels: Record<string, string> = { alive: "Alive", dead: "Disconnected", stopped: "Stopped", error: "Failed", deploying: "Deploying", ready: "Ready" };
  return <Badge variant={value === "alive" ? "secondary" : "outline"}>{t(labels[value] ?? value)}</Badge>;
}
function ResourceError({ error, loading }: { error: string; loading: boolean }) {
  if (error) return <p role="alert" className="mb-3 break-all text-destructive text-sm">{error}</p>;
  return loading ? <p role="status" className="mb-3 flex items-center gap-2 text-muted-foreground text-sm"><Loader2Icon className="size-4 animate-spin" />{t("Loading")}</p> : null;
}
function Empty({ children }: { children: React.ReactNode }) {
  return <p className="rounded-md border border-dashed p-6 text-muted-foreground text-sm">{children}</p>;
}

function Topology({ data, onHost }: { data: IntranetTopology; onHost: (ids: number[]) => void }) {
  const [selected, setSelected] = React.useState("");
  const grouped = [data.nodes.filter((node) => node.kind === "platform"), data.nodes.filter((node) => node.kind === "network"), data.nodes.filter((node) => node.kind === "host"), data.nodes.filter((node) => !["host", "platform", "network"].includes(node.kind))];
  const height = Math.max(240, ...grouped.map((group) => group.length * 78 + 32));
  const positions = new Map<string, { x: number; y: number }>();
  grouped.forEach((nodes, column) => nodes.forEach((node, index) => positions.set(node.id, { x: 110 + column * 250, y: 50 + index * 78 })));
  if (!data.nodes.length) return <Empty>{t("No managed hosts or tunnels in this task yet.")}</Empty>;
  return <div className="space-y-3">
    <p className="text-muted-foreground text-sm">{t("Observed networks, hosts, services and managed tunnel links. Select a host with Shell sessions to filter them.")}</p>
    <div className="max-h-[32rem] overflow-auto rounded-md border bg-muted/20" data-testid="intranet-topology">
      <svg viewBox={`0 0 1020 ${height}`} className="min-w-[900px] w-full" style={{ height }} role="img" aria-label={t("Host and tunnel topology")}>
        {data.edges.map((edge, index) => {
          const source = positions.get(edge.source); const target = positions.get(edge.target);
          if (!source || !target) return null;
          return <g key={`${edge.source}-${edge.target}-${edge.tunnel_id ?? index}`}>
            <line x1={source.x + 75} y1={source.y} x2={target.x - 75} y2={target.y} stroke={edge.status === "alive" ? "#10b981" : "#94a3b8"} strokeWidth={edge.kind === "tunnel" ? 3 : 1.5} strokeDasharray={edge.status === "alive" ? undefined : "6 4"} />
            {edge.tunnel_id && <text x={(source.x + target.x) / 2} y={(source.y + target.y) / 2 - 7} textAnchor="middle" className="fill-current text-[10px]">#{edge.tunnel_id}</text>}
          </g>;
        })}
        {data.nodes.map((node) => {
          const position = positions.get(node.id);
          if (!position) return null;
          const activate = () => { setSelected(node.id); if (node.session_ids?.length) onHost(node.session_ids); };
          return <g key={node.id} role="button" tabIndex={0} aria-label={t("View host {host}", { host: node.label })} onClick={activate} onKeyDown={(event) => { if (event.key === "Enter" || event.key === " ") { event.preventDefault(); activate(); } }} className="cursor-pointer outline-none focus-visible:opacity-70">
            <rect x={position.x - 90} y={position.y - 24} width={180} height={48} rx={8} className={selected === node.id ? "fill-primary/15 stroke-primary" : "fill-card stroke-border"} strokeWidth={selected === node.id ? 2 : 1} />
            <text x={position.x} y={position.y - 2} textAnchor="middle" className="fill-foreground text-[12px]">{node.label.length > 24 ? `${node.label.slice(0, 23)}…` : node.label}</text>
            <text x={position.x} y={position.y + 14} textAnchor="middle" className="fill-muted-foreground text-[10px]">{node.kind === "platform" ? t("OpenAI platform") : `${node.ip || node.kind} · ${(node.session_ids ?? []).length} ${t("Shell sessions")}`}</text>
          </g>;
        })}
      </svg>
    </div>
    <p className="text-muted-foreground text-xs">{t("The graph shows recorded resources; a link does not prove that every internal address is reachable.")}</p>
  </div>;
}

export function ManagedWorkspace({ scope, tab, setTab, tasks }: { scope: IntranetScope; tab: string; setTab: (value: string) => void; tasks: HandoffTaskChoice[] }) {
  const readSessions = React.useCallback((signal: AbortSignal) => intranetAPI.sessions(scope, signal), [scope]);
  const readTunnels = React.useCallback((signal: AbortSignal) => intranetAPI.tunnels(scope, signal), [scope]);
  const readCredentials = React.useCallback((signal: AbortSignal) => intranetAPI.credentials(scope, signal), [scope]);
  const readTopology = React.useCallback((signal: AbortSignal) => intranetAPI.topology(scope, signal), [scope]);
  const [sessions, refreshSessions] = useResource(readSessions, []);
  const [tunnels, refreshTunnels] = useResource(readTunnels, []);
  const [credentials, refreshCredentials] = useResource(readCredentials, []);
  const [topology, refreshTopology] = useResource(readTopology, { nodes: [], edges: [] });
  const [selectedID, setSelectedID] = React.useState<number | null>(null);
  const [handoffID, setHandoffID] = React.useState<number | null>(null);
  const [hostSessions, setHostSessions] = React.useState<number[] | null>(null);
  const [busy, setBusy] = React.useState("");
  const [reconOS, setReconOS] = React.useState("");
  const [actionError, setActionError] = React.useState("");
  const lifetime = React.useRef<AbortController | null>(null);
  React.useEffect(() => {
    const controller = new AbortController(); lifetime.current = controller;
    return () => { controller.abort(); lifetime.current = null; };
  }, []);
  const selected = selectedID === null ? undefined : sessions.value.find((session) => session.id === selectedID && session.status === "alive");
  const visibleSessions = hostSessions ? sessions.value.filter((session) => hostSessions.includes(session.id)) : sessions.value;

  async function action(key: string, run: (signal: AbortSignal) => Promise<unknown>, confirm?: string) {
    const signal = lifetime.current?.signal;
    if (busy || !signal || signal.aborted || (confirm && !window.confirm(confirm))) return;
    setBusy(key); setActionError("");
    try {
      const result = await run(signal);
      if (!signal.aborted && result && typeof result === "object" && "partial" in result && result.partial) {
        const detail = result as { command_errors?: Record<string, string>; asset_errors?: string[] };
        setActionError(t("Recon completed with missing observations: {detail}", { detail: JSON.stringify({ commands: detail.command_errors ?? {}, assets: detail.asset_errors ?? [] }) }));
      }
      if (!signal.aborted) { refreshSessions(); refreshTunnels(); refreshTopology(); }
    } catch (reason) { if (!signal.aborted) setActionError(reason instanceof Error ? reason.message : String(reason)); }
    finally { if (!signal.aborted) setBusy(""); }
  }
  function refreshAll() { refreshSessions(); refreshTunnels(); refreshCredentials(); refreshTopology(); }
  function host(ids: number[]) { setHostSessions(ids); setTab("sessions"); }

  return <div className="space-y-4" data-testid="intranet-managed-resources">
    <TaskEgress scope={scope} />
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex flex-wrap gap-2 text-sm"><Badge variant="outline">{t("Shell sessions")}: {sessions.value.length}</Badge><Badge variant="outline">{t("Tunnels")}: {tunnels.value.length}</Badge><Badge variant="outline">{t("Credentials")}: {credentials.value.length}</Badge></div>
      <label className="flex items-center gap-2 text-xs">{t("Recon target OS")}<select aria-label={t("Recon target OS")} className="rounded-md border bg-background px-2 py-1" value={reconOS} disabled={!!busy} onChange={(event) => setReconOS(event.target.value)}><option value="">{t("Auto")}</option><option value="linux">Linux</option><option value="darwin">macOS</option><option value="windows">Windows</option></select></label>
      <Button variant="outline" size="sm" onClick={refreshAll}><RefreshCwIcon />{t("Refresh resources")}</Button>
    </div>
    {actionError && <p role="alert" className="break-all text-destructive text-sm">{actionError}</p>}
    <Tabs value={tab} onValueChange={setTab}>
      <TabsList className="max-w-full overflow-x-auto"><TabsTrigger value="sessions">{t("Shell sessions")}</TabsTrigger><TabsTrigger value="tunnels">{t("Tunnels")}</TabsTrigger><TabsTrigger value="credentials">{t("Credentials")}</TabsTrigger><TabsTrigger value="topology">{t("Host topology")}</TabsTrigger><TabsTrigger value="scope">{t("Scope review")}</TabsTrigger></TabsList>
      <TabsContent value="sessions">
        <Card><CardHeader><CardTitle>{t("Shell sessions")}</CardTitle><CardDescription>{t("Manage registered target Shell channels. Opening this page never runs a command or probes a host.")}</CardDescription></CardHeader><CardContent>
          <ResourceError error={sessions.error} loading={sessions.loading} />
          {hostSessions && <div className="mb-3 flex items-center gap-2 text-sm">{t("Filtered by selected host")}<Button variant="ghost" size="sm" onClick={() => setHostSessions(null)}>{t("Show all sessions")}</Button></div>}
          {!sessions.loading && !sessions.error && !visibleSessions.length ? <Empty>{t("No Shell sessions. Register a foothold through the task agent before opening its workbench.")}</Empty> : <div className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>ID</TableHead><TableHead>{t("Target")}</TableHead><TableHead>{t("Channel")}</TableHead><TableHead>{t("Status")}</TableHead><TableHead>{t("Last heartbeat")}</TableHead><TableHead>{t("Actions")}</TableHead></TableRow></TableHeader><TableBody>{visibleSessions.map((session) => <TableRow key={session.id} data-testid="intranet-shell-session">
            <TableCell className="font-mono">#{session.id}</TableCell><TableCell className="max-w-64 break-all text-xs">{session.url}</TableCell><TableCell>{session.kind} · {session.lang}</TableCell><TableCell><Status value={session.status} /></TableCell><TableCell className="whitespace-nowrap text-xs">{timestamp(session.last_beat)}</TableCell>
            <TableCell><div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" disabled={session.status !== "alive" || !!busy} onClick={() => setSelectedID(session.id)}><TerminalIcon />{t("Open workbench")}</Button><Button size="sm" variant="outline" disabled={!!busy} onClick={() => void action(`probe:${session.id}`, (signal) => intranetAPI.probe(scope, session.id, signal))}>{t("Probe session")}</Button><Button size="sm" variant="outline" disabled={!!busy || session.status !== "alive"} onClick={() => void action(`recon:${session.id}`, (signal) => intranetAPI.recon(scope, session.id, reconOS, signal), t("Read local network tables through this session? This sends no discovery probes and may propose coverage networks for review."))}>{t("Passive recon")}</Button><Button size="sm" variant="outline" disabled={!!busy} onClick={() => setHandoffID(session.id)}>{t("Session handoff")}</Button><Button size="sm" variant="ghost" disabled={!!busy || session.status === "dead"} onClick={() => void action(`delete:${session.id}`, (signal) => intranetAPI.removeSession(scope, session.id, signal), t("Disconnect Shell session #{id}?", { id: session.id }))}>{t("Disconnect")}</Button></div></TableCell>
          </TableRow>)}</TableBody></Table></div>}
        </CardContent></Card>
      </TabsContent>
      <TabsContent value="tunnels">
        <Card><CardHeader><CardTitle>{t("Tunnels")}</CardTitle><CardDescription>{t("SOCKS tunnels and port forwards owned by this task. Use the task agent to probe and deploy a new tunnel.")}</CardDescription></CardHeader><CardContent>
          <ResourceError error={tunnels.error} loading={tunnels.loading} />
          {!tunnels.loading && !tunnels.error && !tunnels.value.length ? <Empty>{t("No tunnels have been registered for this task.")}</Empty> : <div className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>ID</TableHead><TableHead>{t("Type")}</TableHead><TableHead>{t("Status")}</TableHead><TableHead>{t("Client endpoint")}</TableHead><TableHead>{t("Target")}</TableHead><TableHead>{t("Via session")}</TableHead><TableHead>{t("Last check")}</TableHead><TableHead>{t("Actions")}</TableHead></TableRow></TableHeader><TableBody>{tunnels.value.map((tunnel) => <TableRow key={tunnel.id} data-testid="intranet-tunnel">
            <TableCell className="font-mono">#{tunnel.id}</TableCell><TableCell className="whitespace-nowrap">{tunnel.adapter} · {tunnel.kind === "socks" ? "SOCKS5" : t("Port forward")}</TableCell><TableCell><Status value={tunnel.state} />{tunnel.error && <p className="mt-1 max-w-64 whitespace-normal break-all text-xs text-destructive">{tunnel.error}</p>}</TableCell>
            <TableCell><code className="whitespace-nowrap text-xs">{tunnel.proxy_address || (tunnel.kind === "portfwd" && tunnel.listen_host ? `${tunnel.listen_host}:${tunnel.listen_port}` : "—")}</code>{tunnel.credentials_required && <p className="text-muted-foreground text-xs">{t("Authentication required; credentials stay on the server")}</p>}</TableCell><TableCell className="text-xs">{tunnel.target_host ? `${tunnel.target_host}:${tunnel.target_port}` : "—"}</TableCell><TableCell className="font-mono">#{tunnel.via_session_id}</TableCell><TableCell className="whitespace-nowrap text-xs">{timestamp(tunnel.last_check)}</TableCell>
            <TableCell><Button variant="outline" size="sm" disabled={!!busy || tunnel.state === "stopped"} onClick={() => void action(`teardown:${tunnel.id}`, (signal) => intranetAPI.teardown(scope, tunnel.id, signal), t("Tear down tunnel #{id}? Connections using it will be interrupted.", { id: tunnel.id }))}><UnplugIcon />{t("Tear down")}</Button></TableCell>
          </TableRow>)}</TableBody></Table></div>}
        </CardContent></Card>
      </TabsContent>
      <TabsContent value="credentials">
        <Card><CardHeader><CardTitle>{t("Task credentials")}</CardTitle><CardDescription>{t("Use View or Copy to inspect a saved password. Manage accounts in task details.")}</CardDescription></CardHeader><CardContent><ResourceError error={credentials.error} loading={credentials.loading} />
          {!credentials.loading && !credentials.error && !credentials.value.length ? <Empty>{t("No credentials recorded for this task.")}</Empty> : <div className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>{t("Domain")}</TableHead><TableHead>{t("Username")}</TableHead><TableHead>{t("Password")}</TableHead><TableHead>{t("Source")}</TableHead><TableHead>{t("Note")}</TableHead></TableRow></TableHeader><TableBody>{credentials.value.map((credential) => <TableRow key={credential.id}><TableCell>{credential.domain}</TableCell><TableCell className="font-mono">{credential.username}</TableCell><TableCell className="font-mono">{credential.password ? <SecretValue identity={`task:${credential.task_id}:credential:${credential.id}`} label={t("Password")}
            loadValue={() => api.revealSecret({ resource: "task_credential", id: String(credential.id), task_id: String(credential.task_id), field: "password" })} /> : t("No password recorded")}</TableCell><TableCell>{credential.source}</TableCell><TableCell className="max-w-64 whitespace-normal break-all">{credential.note || "—"}</TableCell></TableRow>)}</TableBody></Table></div>}
        </CardContent></Card>
        <CredentialInventory key={`${scope.taskId}:${scope.companyId ?? ""}`} scope={scope} />
      </TabsContent>
      <TabsContent value="topology"><Card><CardHeader><CardTitle>{t("Host topology")}</CardTitle></CardHeader><CardContent><ResourceError error={topology.error} loading={topology.loading} /><Topology data={topology.value} onHost={host} /></CardContent></Card></TabsContent>
      <TabsContent value="scope"><ScopeSuggestions key={scope.taskId} scope={scope} /></TabsContent>
    </Tabs>
    {handoffID !== null && <SessionHandoff key={`${scope.taskId}:${handoffID}`} scope={scope} sessionID={handoffID} tasks={tasks} onClose={() => setHandoffID(null)} />}
    {selected && <SessionWorkbench key={`${scope.taskId}:${selected.id}`} scope={scope} session={selected} onClose={() => setSelectedID(null)} />}
  </div>;
}
