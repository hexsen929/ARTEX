"use client";

import * as React from "react";
import Link from "next/link";
import { toast } from "sonner";
import { t, intlLocale } from "@/i18n";
import { reportAPI } from "@/lib/report-api";
import type { Finding } from "@/lib/types";
import type {
  FindingCase,
  FindingCaseReview,
  FindingCaseEvent,
  FindingCasePage,
  FindingCaseSuggestion,
  ReportTemplate,
} from "@/lib/report-types";
import { Markdown } from "@/components/markdown";
import { ReportTemplatePicker } from "@/components/report-template-manager";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useQueryState } from "@/hooks/use-query-state";
import { useActiveCompany } from "@/stores/company/company-store";

const failure = (err: unknown) => (err instanceof Error ? t(err.message) : t("Finding case operation failed"));

export function FindingCaseManager() {
  const company = useActiveCompany();
  const [task, setTask] = useQueryState("task_id", "");
  const [taskDraft, setTaskDraft] = React.useState(task);
  const [query, setQuery] = React.useState("");
  const [queryDraft, setQueryDraft] = React.useState("");
  const [page, setPage] = React.useState(1);
  const [list, setList] = React.useState<FindingCasePage | null>(null);
  const [reviews, setReviews] = React.useState<FindingCaseReview[]>([]);
  const [suggestions, setSuggestions] = React.useState<FindingCaseSuggestion[]>([]);
  const [draft, setDraft] = React.useState<FindingCase | null>(null);
  const [members, setMembers] = React.useState<Finding[]>([]);
  const [events, setEvents] = React.useState<FindingCaseEvent[]>([]);
  const [ids, setIDs] = React.useState("");
  const [title, setTitle] = React.useState("");
  const [reason, setReason] = React.useState("");
  const [detachReason, setDetachReason] = React.useState("");
  const [template, setTemplate] = React.useState<ReportTemplate | null>(null);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const sequence = React.useRef(0);
  const load = React.useCallback(async () => {
    const request = ++sequence.current;
    try {
      const [rows, pending, reviewRows] = await Promise.all([
        reportAPI.cases(task, query, page, company),
        task ? reportAPI.suggestions(task) : Promise.resolve([]),
        task ? reportAPI.reviews(task) : Promise.resolve([]),
      ]);
      if (sequence.current !== request) return;
      setList(rows);
      setSuggestions(pending);
      setReviews(reviewRows);
      setError("");
    } catch (err) {
      if (sequence.current === request) setError(failure(err));
    }
  }, [task, query, page, company]);
  React.useEffect(() => {
    void load();
    return () => {
      sequence.current++;
    };
  }, [load]);
  async function open(id: string) {
    const [detail, rows] = await Promise.all([reportAPI.case(id), reportAPI.members(id)]);
    setDraft(detail.case);
    setMembers(rows.items);
    setEvents(detail.events);
  }
  async function action(run: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await run();
      await load();
    } catch (err) {
      setError(failure(err));
    } finally {
      setBusy(false);
    }
  }
  async function group(suggest: boolean) {
    const selected = ids.split(/[\s,]+/).filter(Boolean);
    if (!/^[1-9]\d*$/.test(task) || selected.length < 2 || selected.some((id) => !/^[1-9]\d*$/.test(id)))
      throw new Error(t("Choose a source task and at least two valid finding IDs"));
    const result = await reportAPI.merge(task, selected, title, reason, suggest);
    if (result.case_id) await open(result.case_id);
    toast.success(suggest ? t("Grouping suggestion saved") : t("Finding records grouped"));
  }
  return (
    <div className="space-y-4">
      {error && (
        <p role="alert" className="rounded-md border border-destructive p-3 text-destructive text-sm">
          {error}
        </p>
      )}
      <Card>
        <CardHeader>
          <CardTitle>{t("Finding cases")}</CardTitle>
          <CardDescription>
            {t("Group repeated observations without changing original evidence, verification or severity.")}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <form
            className="flex flex-wrap items-end gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              if (taskDraft && !/^[1-9]\d*$/.test(taskDraft)) {
                setError(t("Invalid task ID"));
                return;
              }
              setTask(taskDraft);
              setQuery(queryDraft);
              setPage(1);
              setDraft(null);
            }}
          >
            <div>
              <Label htmlFor="case-task">{t("Source task ID")}</Label>
              <Input
                id="case-task"
                value={taskDraft}
                onChange={(e) => setTaskDraft(e.target.value)}
                inputMode="numeric"
              />
            </div>
            <div className="min-w-48 flex-1">
              <Label htmlFor="case-query">{t("Search original findings")}</Label>
              <Input id="case-query" value={queryDraft} onChange={(e) => setQueryDraft(e.target.value)} />
            </div>
            <Button type="submit" disabled={busy}>
              {t("Apply")}
            </Button>
            <Button type="button" variant="outline" disabled={busy} onClick={() => void load()}>
              {t("Refresh")}
            </Button>
          </form>
          <div className="overflow-auto">
            <table className="w-full text-left text-sm">
              <thead>
                <tr className="border-b">
                  <th className="p-2">{t("Finding or case")}</th>
                  <th className="p-2">{t("Original records")}</th>
                  <th className="p-2">{t("Version")}</th>
                  <th className="p-2">{t("Actions")}</th>
                </tr>
              </thead>
              <tbody>
                {list?.items.map((row) =>
                  row.case ? (
                    <tr key={`c:${row.case.id}`} className="border-b">
                      <td className="p-2">
                        {row.case.title}
                        <span className="block text-muted-foreground text-xs">
                          #{row.case.id} · {row.case.severity || t("Not assessed")}
                        </span>
                      </td>
                      <td className="p-2">{row.case.count}</td>
                      <td className="p-2">
                        {row.case.version}
                        {row.case.report_version !== row.case.version && (
                          <Badge variant="outline" className="ml-2">
                            {t("Report stale")}
                          </Badge>
                        )}
                      </td>
                      <td className="p-2">
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={busy}
                          onClick={() => void action(() => open(row.case!.id))}
                        >
                          {t("Open case")}
                        </Button>
                      </td>
                    </tr>
                  ) : row.finding ? (
                    <tr key={`f:${row.finding.finding_id}`} className="border-b">
                      <td className="p-2">
                        <Link
                          className="hover:underline"
                          href={`/function/findings/detail?id=${row.finding.finding_id}`}
                        >
                          {row.finding.name || row.finding.vulnclass}
                        </Link>
                        <span className="block text-muted-foreground text-xs">
                          #{row.finding.finding_id} · {row.finding.verification_status}
                        </span>
                      </td>
                      <td className="p-2">1</td>
                      <td className="p-2">{row.finding.evidence_version}</td>
                      <td className="p-2">—</td>
                    </tr>
                  ) : null,
                )}
              </tbody>
            </table>
          </div>
          <div className="flex items-center justify-between gap-2">
            <p className="text-muted-foreground text-sm">
              {list &&
                t("{count} groups or independent findings; {reports} original records match", {
                  count: list.total,
                  reports: list.matching_reports,
                })}
            </p>
            <div className="flex gap-2">
              <Button size="sm" variant="outline" disabled={busy || page <= 1} onClick={() => setPage(page - 1)}>
                {t("Previous")}
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={busy || !list || page * list.page_size >= list.total}
                onClick={() => setPage(page + 1)}
              >
                {t("Next")}
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("Group original findings")}</CardTitle>
          <CardDescription>
            {t("Select the source task above. Use finding record IDs, and give an evidence-based common root cause.")}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <fieldset disabled={busy} className="space-y-3">
            <Label htmlFor="case-ids">{t("Finding record IDs (comma separated)")}</Label>
            <Input id="case-ids" value={ids} onChange={(e) => setIDs(e.target.value)} />
            <Label htmlFor="case-title">{t("Case title")}</Label>
            <Input id="case-title" maxLength={500} value={title} onChange={(e) => setTitle(e.target.value)} />
            <Label htmlFor="case-reason">{t("Grouping reason")}</Label>
            <Textarea id="case-reason" maxLength={8000} value={reason} onChange={(e) => setReason(e.target.value)} />
            <div className="flex flex-wrap gap-2">
              <Button
                disabled={!task || !title.trim() || !reason.trim()}
                onClick={() => void action(() => group(false))}
              >
                {t("Merge original records")}
              </Button>
              <Button
                variant="outline"
                disabled={!task || !title.trim() || !reason.trim()}
                onClick={() => void action(() => group(true))}
              >
                {t("Suggest group for review")}
              </Button>
              <Button
                variant="outline"
                disabled={!task || !ids.trim()}
                onClick={() =>
                  void action(async () => {
                    const selected = ids.split(/[\s,]+/).filter(Boolean);
                    if (selected.some((id) => !/^[1-9]\d*$/.test(id))) throw new Error(t("Invalid finding IDs"));
                    await reportAPI.queueReview(task, selected);
                    toast.success(t("Saved finding review queued"));
                  })
                }
              >
                {t("Ask report agent to review selection")}
              </Button>
            </div>
          </fieldset>
        </CardContent>
      </Card>
      {reviews.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>{t("Saved finding reviews")}</CardTitle>
            <CardDescription>
              {t(
                "The report agent reviews only selected saved records. Evidence changes or missing per-record conclusions prevent completion.",
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            {reviews.map((row) => (
              <div key={row.conversation_id} className="flex flex-wrap justify-between gap-2 rounded-md border p-3">
                <div>
                  <Link href={`/chat?c=${row.conversation_id}`} className="font-medium hover:underline">
                    {t("Review conversation")} #{row.conversation_id}
                  </Link>
                  <p className="text-sm">
                    {t(row.state)} · {row.finding_ids.join(", ")}
                  </p>
                  {row.error && <p className="text-destructive text-sm">{row.error}</p>}
                </div>
                {["queued", "running"].includes(row.state) && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy}
                    onClick={() =>
                      void action(async () => {
                        await reportAPI.stopReview(row.conversation_id);
                      })
                    }
                  >
                    {t("Stop review")}
                  </Button>
                )}
              </div>
            ))}
          </CardContent>
        </Card>
      )}
      {suggestions.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle>{t("Grouping suggestions")}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            {suggestions.map((row) => (
              <div key={row.id} className="space-y-2 rounded-md border p-3">
                <p className="font-medium">{row.title}</p>
                <p className="text-sm">{row.reason}</p>
                <p className="text-muted-foreground text-sm">{row.finding_ids.join(", ")}</p>
                <div className="flex gap-2">
                  <Button
                    size="sm"
                    disabled={busy}
                    onClick={() =>
                      void action(async () => {
                        await reportAPI.resolve(row.id, true);
                      })
                    }
                  >
                    {t("Accept group")}
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy}
                    onClick={() =>
                      void action(async () => {
                        await reportAPI.resolve(row.id, false);
                      })
                    }
                  >
                    {t("Reject group")}
                  </Button>
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
      {draft && (
        <Card>
          <CardHeader>
            <CardTitle>{draft.title}</CardTitle>
            <CardDescription>
              {t("Case version {version}; unified report version {reportVersion}", {
                version: draft.version,
                reportVersion: draft.report_version,
              })}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            {(draft.version !== draft.report_version || !draft.report) && (
              <p role="status" className="rounded-md border p-3 text-sm">
                {t("The unified report is missing or stale. Review original records before using it.")}
              </p>
            )}
            <p className="text-muted-foreground text-sm">{draft.reason}</p>
            <div className="space-y-2">
              {members.map((f) => (
                <div
                  key={f.finding_id}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-md border p-3"
                >
                  <div>
                    <Link className="font-medium hover:underline" href={`/function/findings/detail?id=${f.finding_id}`}>
                      #{f.finding_id} {f.name || f.vulnclass}
                    </Link>
                    <p className="text-muted-foreground text-xs">
                      {f.severity} · {f.verification_status} · {t("Evidence version")} {f.evidence_version}
                    </p>
                  </div>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy || !detachReason.trim()}
                    onClick={() =>
                      void action(async () => {
                        await reportAPI.detach(draft, f.finding_id!, detachReason);
                        await open(draft.id);
                      })
                    }
                  >
                    {t("Detach original record")}
                  </Button>
                </div>
              ))}
            </div>
            <Label htmlFor="case-detach">{t("Reason for detaching an original record")}</Label>
            <Input id="case-detach" value={detachReason} onChange={(e) => setDetachReason(e.target.value)} />
            <fieldset disabled={busy || !draft.active} className="space-y-3">
              <Label htmlFor="case-report-title">{t("Case title")}</Label>
              <Input
                id="case-report-title"
                value={draft.title}
                onChange={(e) => setDraft({ ...draft, title: e.target.value })}
              />
              <Label htmlFor="case-report-severity">{t("Unified severity")}</Label>
              <Select
                value={draft.severity || "unassessed"}
                onValueChange={(severity) => setDraft({ ...draft, severity })}
              >
                <SelectTrigger id="case-report-severity">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="unassessed" disabled>
                    {t("Not assessed")}
                  </SelectItem>
                  {["critical", "high", "medium", "low"].map((level) => (
                    <SelectItem key={level} value={level}>
                      {t(level)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <Label htmlFor="case-severity-reason">{t("Severity rationale")}</Label>
              <Textarea
                id="case-severity-reason"
                value={draft.severity_reason}
                onChange={(e) => setDraft({ ...draft, severity_reason: e.target.value })}
              />
              <Label htmlFor="case-report">{t("Unified case report")}</Label>
              <Textarea
                id="case-report"
                className="min-h-64 font-mono text-sm"
                value={draft.report ?? ""}
                onChange={(e) => setDraft({ ...draft, report: e.target.value })}
              />
              <Button
                disabled={!draft.report?.trim() || !draft.severity || !draft.severity_reason.trim()}
                onClick={() =>
                  void action(async () => {
                    await reportAPI.saveCaseReport(draft);
                    await open(draft.id);
                  })
                }
              >
                {t("Save unified report")}
              </Button>
            </fieldset>
            {draft.report && <Markdown text={draft.report} />}
            <ReportTemplatePicker value={template} onChange={setTemplate} />
            <div className="flex flex-wrap gap-2">
              <Button
                disabled={busy || !draft.active}
                onClick={() => void action(() => reportAPI.exportCase(draft, "docx", template))}
              >
                {t("Export case to Word")}
              </Button>
              <Button
                variant="outline"
                disabled={busy || !draft.active}
                onClick={() => void action(() => reportAPI.exportCase(draft, "md"))}
              >
                {t("Export case to Markdown")}
              </Button>
              <Button variant="outline" disabled={busy} onClick={() => void action(() => open(draft.id))}>
                {t("Reload saved case")}
              </Button>
            </div>
            <div className="space-y-2">
              <h3 className="font-medium">{t("Case history")}</h3>
              {events.map((event) => (
                <div key={event.id} className="border-b py-2 text-sm">
                  <p>
                    {event.action} · {event.actor} · {new Date(event.created_at).toLocaleString(intlLocale)}
                  </p>
                  <p className="text-muted-foreground">{event.reason}</p>
                </div>
              ))}
            </div>
          </CardContent>
        </Card>
      )}
    </div>
  );
}
