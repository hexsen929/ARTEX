import { http } from "@/lib/api";

export type IntranetScope = { taskId: string; companyId: number | null };
export type ShellSession = {
  id: number;
  kind: string;
  host_asset_id?: number;
  url: string;
  lang: string;
  status: string;
  created_by_task: number;
  created_by_intent?: number;
  last_beat: string;
  created_at: string;
};
export type IntranetTunnel = {
  id: number;
  task_id: number;
  kind: string;
  adapter: string;
  listen_host: string;
  listen_port: number;
  proxy_address?: string;
  credentials_required?: boolean;
  target_host?: string;
  target_port?: number;
  via_session_id: number;
  state: string;
  last_check: string;
  error?: string;
};
export type IntranetCredential = {
  id: number;
  task_id: number;
  domain: string;
  username: string;
  password: string;
  source: string;
  note?: string;
};
export type IntranetTopology = {
  nodes: { id: string; label: string; kind: string; ip: string; session_ids: number[]; status: string }[];
  edges: { source: string; target: string; kind: string; tunnel_id?: number; status: string }[];
};
export type TaskEgressRoute = {
  mode: "direct" | "global" | "tunnel" | "blocked";
  address?: string;
  tunnel_id?: number;
  pool_node_id?: string;
  capture: boolean;
  error?: string;
};
export type TaskEgressIPResult = { ok: boolean; ip?: string; error?: string; error_code?: string };
export type TaskEgressReport = {
  task_id: number;
  route: TaskEgressRoute;
  probe_url: string;
  checked_at?: string;
  task?: TaskEgressIPResult;
  direct?: TaskEgressIPResult;
  same_ip?: boolean;
};
export type SessionHandoffs = { session_id: number; owner_task_id: number; task_ids: number[] };
export type ReconScopeSuggestion = { id: number; task_id: number; network: string; sample_ips: string[]; hits: number; status: string };
export type SessionFile = { id: number; path: string; content: string; content_base64: string; truncated: boolean };

function scoped(path: string, scope: IntranetScope): string {
  const query = new URLSearchParams({ task_id: scope.taskId });
  if (scope.companyId !== null) query.set("company_id", String(scope.companyId));
  return `${path}?${query}`;
}
function mutate<T>(path: string, scope: IntranetScope, body?: unknown, method = "POST", signal?: AbortSignal) {
  return http<T>(scoped(path, scope), { method, signal, ...(body === undefined ? {} : { body: JSON.stringify(body) }) });
}
export const intranetAPI = {
  egress: (scope: IntranetScope, signal?: AbortSignal) => http<TaskEgressReport>(scoped("/intranet/egress", scope), { signal, cache: "no-store" }),
  probeEgress: (scope: IntranetScope, compareDirect: boolean, signal?: AbortSignal) => mutate<TaskEgressReport>("/intranet/egress", scope, { compare_direct: compareDirect }, "POST", signal),
  sessions: (scope: IntranetScope, signal?: AbortSignal) => http<{ sessions: ShellSession[] }>(scoped("/sessions", scope), { signal }).then((r) => r.sessions ?? []),
  tunnels: (scope: IntranetScope, signal?: AbortSignal) => http<{ tunnels: IntranetTunnel[] }>(scoped("/tunnels", scope), { signal }).then((r) => r.tunnels ?? []),
  credentials: (scope: IntranetScope, signal?: AbortSignal) => http<{ credentials: IntranetCredential[] }>(scoped("/intranet/credentials", scope), { signal }).then((r) => r.credentials ?? []),
  topology: (scope: IntranetScope, signal?: AbortSignal) => http<IntranetTopology>(scoped("/intranet/topology", scope), { signal }),
  handoffs: (scope: IntranetScope, id: number, signal?: AbortSignal) => http<SessionHandoffs>(scoped(`/sessions/${id}/handoff`, scope), { signal }),
  grantHandoff: (scope: IntranetScope, id: number, targetID: number, signal?: AbortSignal) => mutate(`/sessions/${id}/handoff`, scope, { task_id: targetID }, "POST", signal),
  revokeHandoff: (scope: IntranetScope, id: number, targetID: number, signal?: AbortSignal) => mutate(`/sessions/${id}/handoff/${targetID}`, scope, undefined, "DELETE", signal),
  pendingScope: (scope: IntranetScope, signal?: AbortSignal) => http<{ items: ReconScopeSuggestion[] }>(scoped(`/tasks/${encodeURIComponent(scope.taskId)}/pending-scope`, scope), { signal }).then((r) => r.items ?? []),
  decideScope: (scope: IntranetScope, id: number, action: "approve" | "dismiss", signal?: AbortSignal) => mutate(`/tasks/${encodeURIComponent(scope.taskId)}/pending-scope/${id}/decide`, scope, { action }, "POST", signal),
  recon: (scope: IntranetScope, id: number, os: string, signal?: AbortSignal) => mutate(`/sessions/${id}/recon`, scope, { os }, "POST", signal),
  probe: (scope: IntranetScope, id: number, signal?: AbortSignal) => mutate<{ status: string }>(`/sessions/${id}/probe`, scope, undefined, "POST", signal),
  exec: (scope: IntranetScope, id: number, command: string, timeout: number, signal?: AbortSignal) => mutate<{ stdout: string; stderr: string }>(`/sessions/${id}/exec`, scope, { command, timeout }, "POST", signal),
  read: (scope: IntranetScope, id: number, path: string, signal?: AbortSignal) => mutate<SessionFile>(`/sessions/${id}/read`, scope, { path }, "POST", signal),
  write: (scope: IntranetScope, id: number, path: string, content_base64: string, signal?: AbortSignal) => mutate<{ bytes: number }>(`/sessions/${id}/write`, scope, { path, content_base64 }, "POST", signal),
  removeSession: (scope: IntranetScope, id: number, signal?: AbortSignal) => mutate<{ status: string }>(`/sessions/${id}`, scope, undefined, "DELETE", signal),
  teardown: (scope: IntranetScope, id: number, signal?: AbortSignal) => mutate<{ state: string }>(`/tunnels/${id}/teardown`, scope, undefined, "POST", signal),
};
