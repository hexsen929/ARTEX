import { http } from "@/lib/api";

// Independent verification has a separate history and verdict contract from
// remediation retests. Snapshots are intentionally absent from this projection.
export type FindingCheck = {
  id: number;
  finding_id: number;
  kind: "verify" | "retest";
  conversation_id: number | null;
  status: "pending" | "running" | "completed" | "failed" | "stopped";
  verdict: "" | "verified" | "false_positive" | "inconclusive";
  summary: string;
  evidence: string;
  error: string;
  applied: boolean;
  apply_note: string;
  created_at: string;
  started_at: string | null;
  finished_at: string | null;
};

const checksPath = (findingId: string) => `/exploration/findings/${encodeURIComponent(findingId)}/checks`;

export async function listFindingChecks(findingId: string, signal?: AbortSignal): Promise<FindingCheck[]> {
  const result = await http<{ checks: FindingCheck[] }>(checksPath(findingId), { signal });
  return result.checks;
}

export function startFindingCheck(findingId: string, signal?: AbortSignal) {
  return http<{ check: FindingCheck; created: boolean }>(checksPath(findingId), {
    method: "POST",
    signal,
    body: JSON.stringify({ kind: "verify" }),
  });
}
