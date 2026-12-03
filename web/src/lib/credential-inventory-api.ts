import { http } from "@/lib/api";
import type { IntranetScope } from "@/lib/intranet-api";

export type InventoryCredentialKind = "password" | "hash" | "token" | "api_key" | "certificate" | "ssh_key" | "other";
export type InventoryCredential = {
  id: number;
  task_id: number;
  kind: InventoryCredentialKind;
  domain: string;
  username_masked: string;
  has_secret: boolean;
  has_note: boolean;
  source: "manual" | "import";
  source_task_id: number;
  source_host_asset_id?: number;
  source_intent_id?: number;
  source_session_id?: number;
  verified: boolean;
  verified_at?: string;
  created_at: string;
  updated_at: string;
};
export type InventoryCredentialInput = {
  kind: InventoryCredentialKind;
  domain: string;
  username: string;
  secret: string;
  note: string;
  source?: "manual" | "import";
  source_task_id?: number;
  source_host_asset_id?: number;
  source_intent_id?: number;
  source_session_id?: number;
};
export type InventoryCredentialPatch = Partial<Pick<InventoryCredentialInput, "kind" | "domain" | "username" | "secret" | "note">>;
export type InventoryCredentialPage = { items: InventoryCredential[]; total: number; limit: number; offset: number };
export type InventorySuggestionTarget = { domain: string; asset_id: number };
export type InventorySuggestion = { credential_id: number; task_id: number; score: number; verified: boolean; reasons: string[] };
export type InventorySuggestionPlan = { items: InventorySuggestion[]; total_candidates: number; truncated: boolean; actions_taken: number };

function path(scope: IntranetScope, suffix = "", pagination?: { limit: number; offset: number }) {
  const query = new URLSearchParams({ task_id: scope.taskId });
  if (scope.companyId !== null) query.set("company_id", String(scope.companyId));
  if (pagination) { query.set("limit", String(pagination.limit)); query.set("offset", String(pagination.offset)); }
  return `/credential-inventory${suffix}?${query}`;
}
function mutate<T>(scope: IntranetScope, suffix: string, method: string, body: unknown, signal?: AbortSignal) {
  return http<T>(path(scope, suffix), { method, signal, ...(body === undefined ? {} : { body: JSON.stringify(body) }) });
}

export const credentialInventoryAPI = {
  list: (scope: IntranetScope, offset = 0, signal?: AbortSignal) => http<InventoryCredentialPage>(path(scope, "", { limit: 25, offset }), { signal, cache: "no-store" }),
  get: (scope: IntranetScope, id: number, signal?: AbortSignal) => http<InventoryCredential>(path(scope, `/${id}`), { signal, cache: "no-store" }),
  create: (scope: IntranetScope, value: InventoryCredentialInput, signal?: AbortSignal) => mutate<InventoryCredential>(scope, "", "POST", value, signal),
  update: (scope: IntranetScope, id: number, value: InventoryCredentialPatch, signal?: AbortSignal) => mutate<InventoryCredential>(scope, `/${id}`, "PATCH", value, signal),
  verify: (scope: IntranetScope, id: number, verified: boolean, signal?: AbortSignal) => mutate<InventoryCredential>(scope, `/${id}/verification`, "POST", { verified }, signal),
  remove: (scope: IntranetScope, id: number, signal?: AbortSignal) => mutate<void>(scope, `/${id}`, "DELETE", undefined, signal),
  plan: (scope: IntranetScope, value: InventorySuggestionTarget, signal?: AbortSignal) => mutate<InventorySuggestionPlan>(scope, "/reuse-plan", "POST", value, signal),
};
