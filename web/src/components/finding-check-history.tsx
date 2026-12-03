"use client";

import * as React from "react";

import Link from "next/link";

import { ShieldCheckIcon } from "lucide-react";
import { toast } from "sonner";

import { Markdown } from "@/components/markdown";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { intlLocale, t } from "@/i18n";
import { type FindingCheck, listFindingChecks, startFindingCheck } from "@/lib/finding-checks";
import { setVisibleInterval } from "@/lib/polling";

const checkStatusLabels = {
  pending: t("Waiting to start"),
  running: t("Verifying"),
  completed: t("Completed"),
  failed: t("Verification failed"),
  stopped: t("Stopped"),
};
const checkVerdictLabels = {
  verified: t("Verified"),
  false_positive: t("False positive"),
  inconclusive: t("Inconclusive"),
};

function activeCheck(item: FindingCheck) {
  return item.status === "pending" || item.status === "running";
}

function checkTime(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.valueOf()) ? value : date.toLocaleString(intlLocale);
}

function applicationNote(item: FindingCheck) {
  if (item.applied)
    return t("Applied to the unchanged source evidence; explicit human disposition is preserved.");
  if (item.apply_note === "source_changed")
    return t("Source evidence changed during this check. Its historical conclusion was kept but was not applied; start a new verification.");
  return t("Historical conclusion only; no finding state was changed.");
}

export function FindingCheckHistory({
  findingId,
  findingName,
  readOnly = false,
  onCompleted,
}: {
  findingId: string;
  findingName?: string;
  readOnly?: boolean;
  onCompleted?: () => void;
}) {
  const [items, setItems] = React.useState<FindingCheck[] | null>(null);
  const [error, setError] = React.useState("");
  const [confirming, setConfirming] = React.useState(false);
  const [submitting, setSubmitting] = React.useState(false);
  const submitLock = React.useRef(false);
  const requestSeq = React.useRef(0);
  const request = React.useRef<AbortController | null>(null);
  const submission = React.useRef<AbortController | null>(null);
  const previousItems = React.useRef<FindingCheck[]>([]);
  const completedCallback = React.useRef(onCompleted);

  React.useEffect(() => {
    completedCallback.current = onCompleted;
  }, [onCompleted]);

  const load = React.useCallback(async () => {
    const seq = ++requestSeq.current;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    try {
      const rows = await listFindingChecks(findingId, controller.signal);
      if (seq !== requestSeq.current || controller.signal.aborted) return;
      const completed = previousItems.current.some(
        (item) => activeCheck(item) && rows.some((row) => row.id === item.id && !activeCheck(row)),
      );
      previousItems.current = rows;
      setItems(rows);
      setError("");
      if (completed) completedCallback.current?.();
    } catch (e) {
      if (seq === requestSeq.current && !controller.signal.aborted)
        setError(e instanceof Error ? e.message : String(e));
    }
  }, [findingId]);

  React.useEffect(() => {
    submission.current?.abort();
    submission.current = null;
    submitLock.current = false;
    setSubmitting(false);
    setConfirming(false);
    previousItems.current = [];
    setItems(null);
    setError("");
    void load();
    return () => {
      requestSeq.current++;
      request.current?.abort();
      submission.current?.abort();
      submission.current = null;
      submitLock.current = false;
    };
  }, [load]);

  React.useEffect(() => {
    if (items === null) return;
    // Keep discovering automatic checks after an initially empty history. The
    // shared poller pauses hidden tabs and waits for a slow refresh to finish.
    return setVisibleInterval(load, items.some(activeCheck) ? 3000 : 10000);
  }, [items, load]);

  async function start() {
    if (submitLock.current || readOnly || items?.some(activeCheck)) return;
    submitLock.current = true;
    const controller = new AbortController();
    submission.current = controller;
    setSubmitting(true);
    setError("");
    try {
      const result = await startFindingCheck(findingId, controller.signal);
      if (controller.signal.aborted) return;
      requestSeq.current++;
      request.current?.abort();
      const rows = [result.check, ...previousItems.current.filter((item) => item.id !== result.check.id)];
      previousItems.current = rows;
      setItems(rows);
      setConfirming(false);
      toast.success(
        result.created
          ? t("Independent verification started; view its session for progress.")
          : t("An independent verification is already active; view the existing session."),
      );
      void load();
    } catch (e) {
      if (controller.signal.aborted) return;
      const message = e instanceof Error ? e.message : String(e);
      setError(message);
      toast.error(t("Failed to start verification: {error}", { error: message }));
    } finally {
      if (submission.current === controller) {
        submission.current = null;
        submitLock.current = false;
        setSubmitting(false);
      }
    }
  }

  const running = items?.find(activeCheck);

  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1.5">
          <CardTitle>{t("Independent verification")}</CardTitle>
          <CardDescription>
            {t("Checks the original finding independently and keeps an immutable snapshot, conclusion and evidence for each run.")}
          </CardDescription>
        </div>
        <div className="flex flex-wrap gap-2">
          {running?.conversation_id != null ? (
            <Button asChild variant="outline" size="sm">
              <Link href={`/chat?c=${running.conversation_id}`}>
                <Spinner data-icon="inline-start" aria-hidden="true" />
                {t("Verifying")}
              </Link>
            </Button>
          ) : null}
          {!readOnly ? (
            <Button size="sm" disabled={submitting || !!running || items === null || !!error} onClick={() => setConfirming(true)}>
              <ShieldCheckIcon data-icon="inline-start" />
              {t("Start verification")}
            </Button>
          ) : null}
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {error ? (
          <Alert variant="destructive">
            <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
              <span className="break-words">{t("Verification request failed: {error}", { error })}</span>
              <Button variant="outline" size="sm" onClick={() => void load()}>{t("Retry")}</Button>
            </AlertDescription>
          </Alert>
        ) : null}
        {!error && items === null ? <Skeleton className="h-16 w-full" /> : null}
        {!error && items?.length === 0 ? (
          <p className="text-muted-foreground text-sm">{t("No independent verification records.")}</p>
        ) : null}
        {items?.map((item) => (
          <div key={item.id} className="flex min-w-0 flex-col gap-2 rounded-lg border p-3">
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant={item.status === "completed" && item.verdict === "false_positive" ? "destructive" : "secondary"}>
                {item.status === "completed" && item.verdict
                  ? checkVerdictLabels[item.verdict]
                  : checkStatusLabels[item.status]}
              </Badge>
              <span className="text-muted-foreground text-xs">#{item.id} · {checkTime(item.created_at)}</span>
              {item.conversation_id != null ? (
                <Button asChild variant="ghost" size="sm" className="ml-auto">
                  <Link href={`/chat?c=${item.conversation_id}`}>{t("View session")}</Link>
                </Button>
              ) : (
                <span className="text-muted-foreground text-xs">{t("Conversation deleted")}</span>
              )}
            </div>
            {item.summary ? <p className="whitespace-pre-wrap break-words text-sm">{item.summary}</p> : null}
            {item.error ? <p className="whitespace-pre-wrap break-words text-destructive text-sm">{item.error}</p> : null}
            {item.status === "completed" && item.verdict && item.verdict !== "inconclusive" ? (
              <p className="text-muted-foreground text-xs">
                {applicationNote(item)}
              </p>
            ) : null}
            {item.finished_at ? (
              <span className="text-muted-foreground text-xs">{t("Finished: {time}", { time: checkTime(item.finished_at) })}</span>
            ) : null}
            {item.evidence ? (
              <details className="min-w-0">
                <summary className="cursor-pointer text-sm">{t("Verification evidence")}</summary>
                <div className="mt-3 overflow-x-auto"><Markdown text={item.evidence} /></div>
              </details>
            ) : null}
          </div>
        ))}
      </CardContent>
      {confirming ? (
        <Dialog open onOpenChange={(open) => !open && !submitLock.current && setConfirming(false)}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>{t("Verify finding #{id}", { id: findingId })}</DialogTitle>
              <DialogDescription className="break-words">
                {findingName ? <span className="mb-2 block">{findingName}</span> : null}
                {t("The verifier reads a source snapshot, follows current scope and approvals, and attempts a targeted independent check. Only a successfully completed conclusion against unchanged evidence can update verification; an explicit human disposition is preserved.")}
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" disabled={submitting} onClick={() => setConfirming(false)}>{t("Cancel")}</Button>
              <Button disabled={submitting || !!running} onClick={() => void start()}>
                {submitting ? <Spinner data-icon="inline-start" /> : <ShieldCheckIcon data-icon="inline-start" />}
                {submitting ? t("Creating…") : t("Start verification")}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </Card>
  );
}
