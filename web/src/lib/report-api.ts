import { http } from "@/lib/api";
import { auth } from "@/lib/auth";
import { t } from "@/i18n";
import type { Finding } from "@/lib/types";
import type {
  FindingCase,
  FindingCaseReview,
  FindingCaseEvent,
  FindingCasePage,
  FindingCaseSuggestion,
  ReportTemplate,
  StructuredReproduction,
} from "@/lib/report-types";

const put = <T>(path: string, data: unknown) => http<T>(path, { method: "PUT", body: JSON.stringify(data) });
const post = <T>(path: string, data: unknown) => http<T>(path, { method: "POST", body: JSON.stringify(data) });

export const reportAPI = {
  queueReview: (taskID: string, ids: string[]) =>
    post<FindingCaseReview>("/finding-reviews", { task_id: taskID, finding_ids: ids }),
  reviews: (taskID: string) =>
    http<{ items: FindingCaseReview[] }>(`/finding-reviews?task_id=${encodeURIComponent(taskID)}`).then((r) => r.items),
  stopReview: (id: number) => post(`/finding-reviews/${id}/stop`, {}),
  templates: () => http<{ items: ReportTemplate[] }>("/report-templates").then((r) => r.items),
  saveTemplate: (row: ReportTemplate) =>
    row.id ? put<ReportTemplate>(`/report-templates/${row.id}`, row) : post<ReportTemplate>("/report-templates", row),
  deleteTemplate: (row: ReportTemplate) =>
    http(`/report-templates/${row.id}?version=${row.version}`, { method: "DELETE" }),
  saveReproduction: (finding: Finding, reproduction: StructuredReproduction, contextTask?: string) =>
    put<Finding>(
      `/exploration/findings/${finding.finding_id ?? finding.id}/reproduction${contextTask ? `?context_task=${encodeURIComponent(contextTask)}` : ""}`,
      { evidence_version: finding.evidence_version, reproduction },
    ),
  cases: (taskID: string, query: string, page: number, company = "") =>
    http<FindingCasePage>(
      `/finding-cases?${new URLSearchParams({ task_id: taskID, q: query, page: String(page), limit: "20", company })}`,
    ),
  case: (id: string) => http<{ case: FindingCase; events: FindingCaseEvent[] }>(`/finding-cases/${id}`),
  members: (id: string) => http<{ items: Finding[]; total: number }>(`/finding-cases/${id}/members?limit=100`),
  merge: (taskID: string, ids: string[], title: string, reason: string, suggest: boolean) =>
    post<{ case_id?: string; suggestion_id?: string }>(`/finding-cases/${suggest ? "suggestions" : "merge"}`, {
      task_id: taskID,
      finding_ids: ids,
      title,
      reason,
    }),
  saveCaseReport: (row: FindingCase) =>
    put(`/finding-cases/${row.id}/report`, {
      version: row.version,
      title: row.title,
      report: row.report ?? "",
      severity: row.severity,
      severity_reason: row.severity_reason,
    }),
  detach: (row: FindingCase, findingID: string, reason: string) =>
    http(`/finding-cases/${row.id}/members/${findingID}`, { method: "DELETE", body: JSON.stringify({ reason }) }),
  suggestions: (taskID: string) =>
    http<FindingCaseSuggestion[]>(`/finding-cases/suggestions?task_id=${encodeURIComponent(taskID)}`),
  resolve: (id: string, accept: boolean) =>
    post(`/finding-cases/suggestions/${id}/resolve`, { accept, exclude_ids: [] }),
  exportCase: async (row: FindingCase, format: "md" | "docx", template?: ReportTemplate | null) => {
    const query = new URLSearchParams({ version: String(row.version), format });
    if (template && format === "docx") {
      query.set("template_id", String(template.id));
      query.set("template_version", String(template.version));
    }
    const token = auth.getToken();
    const response = await fetch(`/api/finding-cases/${row.id}/export?${query}`, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });
    if (response.status === 401) {
      auth.clearToken();
      window.location.href = "/login";
      throw new Error(t("Unauthorized"));
    }
    if (!response.ok) {
      const error = (await response.json().catch(() => ({}))) as { error?: string };
      throw new Error(t(error.error ?? "Case export failed"));
    }
    const url = URL.createObjectURL(await response.blob());
    const a = document.createElement("a");
    a.href = url;
    a.download = `finding-case-${row.id}.${format}`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  },
};
