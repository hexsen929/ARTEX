// This endpoint is intentionally independent of the large task/stats DTO.
export interface ResourcePoint {
  at: string;
  cpu_percent: number | null;
  memory_percent: number | null;
  disk_percent: number | null;
  memory_used_bytes?: number;
  memory_total_bytes?: number;
  disk_used_bytes?: number;
  disk_total_bytes?: number;
  unavailable?: string[];
}

export interface RuntimeResources {
  status: "warming_up" | "unavailable" | "ok" | "partial" | "stale";
  interval_seconds: number;
  window_seconds: number;
  platform: string;
  uptime_seconds?: number;
  current?: ResourcePoint;
  history: ResourcePoint[];
}

export interface SidebarStatus {
  tasks: { total: number; running: number; queued: number; paused: number; terminal: number };
  resources: RuntimeResources;
}

export function resourcePercentLabel(value: number | null | undefined): string {
  return value == null || !Number.isFinite(value) ? "—" : `${Math.max(0, Math.min(100, value)).toFixed(1)}%`;
}

// Null samples remain null: the chart must show a gap, not a made-up 0%.
export function resourceChartPoints(rows: readonly ResourcePoint[], now: number) {
  return rows
    .map((row) => ({ ...row, sample_time: new Date(row.at).getTime() }))
    .filter((row) => Number.isFinite(row.sample_time) && row.sample_time >= now - 60_000 && row.sample_time <= now + 5_000)
    .sort((left, right) => left.sample_time - right.sample_time);
}

export function isSidebarStatus(value: unknown): value is SidebarStatus {
  if (value === null || typeof value !== "object") return false;
  const candidate = value as Partial<SidebarStatus>;
  if (!candidate.tasks || !candidate.resources || !Array.isArray(candidate.resources.history)) return false;
  return ["total", "running", "queued", "paused", "terminal"].every((key) => {
    const count = candidate.tasks?.[key as keyof SidebarStatus["tasks"]];
    return typeof count === "number" && Number.isFinite(count) && count >= 0;
  });
}
