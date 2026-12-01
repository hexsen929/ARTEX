import { http } from "@/lib/api";

export interface MemorySettings {
  enabled: boolean;
  auto_extract: boolean;
  global_share: boolean;
  profile_id: number;
  max_entries: number;
  max_tokens: number;
  max_jobs_per_hour: number;
  retention_days: number;
  epoch: number;
  learn_after: string;
  model_available: boolean;
  model_error?: string;
}
export interface MemoryEntry {
  id: number;
  version: number;
  title: string;
  content: string;
  kind: string;
  status: string;
  applicability: string;
  confidence: string;
  target: string;
  tags: string[];
  allowed_roles: string[];
  origin_task_id: number;
  origin_conversation_id: number;
  agent_key: string;
  session_id: string;
  source_kind: string;
  source_id: string;
  source_version: number;
  automatic: boolean;
  expires_at?: string | null;
  updated_at: string;
  use_count: number;
  evidence_ids?: string[];
  share_scope: string;
}
export interface MemoryLearning {
  status: string;
  queued: number;
  running: number;
  processed: number;
  retryable_failed: number;
  stopped_failed: number;
  attempts_last_hour: number;
  max_calls_per_hour: number;
  entry_count: number;
  next_budget_at?: string;
  last_result?: string;
  outcome_counts: Record<string, number>;
}
export interface MemoryUsage { id: number; entry_id: number; entry_version: number; task_id: number; conversation_id: number; agent_key: string; result: string; created_at: string }
export interface MemoryHistory { queued: number; scanned: number; has_more: boolean; next_cursor: string; queue_full: boolean; interrupted: boolean; unit: "stages" }
export type MemoryInput = Pick<MemoryEntry,"title"|"content"|"kind"|"status"|"applicability"|"confidence"|"target"|"tags"|"allowed_roles"|"origin_task_id"|"origin_conversation_id"|"agent_key"|"session_id"|"expires_at"> & {never_expires?:boolean};
export type MemoryPatch = Partial<Pick<MemoryEntry,"title"|"content"|"kind"|"status"|"applicability"|"confidence"|"target"|"tags"|"allowed_roles"|"expires_at">> & {version: number};
export const memoryAPI = {
  list: (query: {q?:string;kind?:string;status?:string;limit?:number;offset?:number} = {}, signal?: AbortSignal) => {
    const params = new URLSearchParams();
    for (const [key,value] of Object.entries(query)) if (value !== undefined && value !== "") params.set(key,String(value));
    return http<{items:MemoryEntry[];total:number}>(`/memories?${params}`,{signal});
  },
  create: (input: MemoryInput) => http<MemoryEntry>("/memories",{method:"POST",body:JSON.stringify(input)}),
  update: (id: number, input: MemoryPatch) => http<MemoryEntry>(`/memories/${id}`,{method:"PATCH",body:JSON.stringify(input)}),
  remove: (id: number, version: number) => http<{deleted:boolean}>(`/memories/${id}`,{method:"DELETE",body:JSON.stringify({version})}),
  settings: () => http<MemorySettings>("/memories/settings"),
  saveSettings: (settings: MemorySettings) => {
    const {enabled,auto_extract,global_share,profile_id,max_entries,max_tokens,max_jobs_per_hour,retention_days,epoch} = settings;
    return http<MemorySettings>("/memories/settings",{method:"PUT",body:JSON.stringify({enabled,auto_extract,global_share,profile_id,max_entries,max_tokens,max_jobs_per_hour,retention_days,epoch})});
  },
  learning: () => http<MemoryLearning>("/memories/learning"),
  usage: () => http<{items:MemoryUsage[]}>("/memories/usage?limit=30"),
  extract: async (taskID: number, cursor = "") => {
    const result = await http<MemoryHistory>("/memories/extract",{method:"POST",body:JSON.stringify({task_id:taskID,cursor})});
    if (result.unit !== "stages" || !Number.isSafeInteger(result.queued) || result.queued<0 || !Number.isSafeInteger(result.scanned) || result.scanned<result.queued || result.scanned>50 || result.has_more !== Boolean(result.next_cursor)) throw new Error("Memory history scan returned incomplete progress");
    return result;
  },
};
