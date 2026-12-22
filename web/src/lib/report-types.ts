import type { Finding } from "@/lib/types";

export interface ReportTemplate {
  id: number;
  version: number;
  name: string;
  title: string;
  company: string;
  client: string;
  project: string;
  personnel: string;
  locale: string;
  footer: string;
  logo: string;
}
export interface StructuredReproduction {
  entry_point: string;
  prerequisites: string[];
  steps: ReproductionStep[];
  shortest_path?: ShortestPathStep[];
  actual_chain_difference?: string;
  provenance: string;
}
export interface ShortestPathStep {
  title: string;
  request: string;
  expected: string;
  proves?: string;
}
export interface ReproductionStep {
  title: string;
  request: string;
  response: string;
  expected: string;
  proves: string;
  traffic_ids: string[];
}
export interface FindingCase {
  id: string;
  task_id?: string | null;
  title: string;
  reason: string;
  severity: string;
  severity_reason: string;
  report?: string;
  version: number;
  report_version: number;
  active: boolean;
  count: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  created_at: string;
}
export interface FindingCaseEvent {
  id: string;
  action: string;
  actor: string;
  reason: string;
  finding_ids: number[];
  created_at: string;
}
export interface FindingCaseRow {
  case?: FindingCase;
  finding?: Finding;
  matched_ids: number[];
}
export interface FindingCasePage {
  items: FindingCaseRow[];
  total: number;
  matching_reports: number;
  page: number;
  page_size: number;
  stats: { total: number; reports: number };
}
export interface FindingCaseSuggestion {
  id: string;
  task_id: string;
  finding_ids: string[];
  title: string;
  reason: string;
  state: string;
}

export interface FindingCaseReview {
  conversation_id: number;
  task_id: string;
  state: "queued" | "running" | "done" | "failed" | "stopped";
  finding_ids: number[];
  reviewed_ids: number[];
  conclusion: unknown;
  error: string;
}
