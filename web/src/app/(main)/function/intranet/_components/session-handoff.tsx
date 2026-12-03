"use client";

import * as React from "react";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { t } from "@/i18n";
import { intranetAPI, type IntranetScope, type SessionHandoffs } from "@/lib/intranet-api";

export type HandoffTaskChoice = { id: string; name?: string; description: string };
export function SessionHandoff({ scope, sessionID, tasks, onClose }: { scope: IntranetScope; sessionID: number; tasks: HandoffTaskChoice[]; onClose: () => void }) {
  const [state, setState] = React.useState<SessionHandoffs | null>(null);
  const [target, setTarget] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [revision, refresh] = React.useReducer((value: number) => value + 1, 0);
  const lifetime = React.useRef<AbortController | null>(null);
  React.useEffect(() => { const controller = new AbortController(); lifetime.current = controller; return () => { controller.abort(); lifetime.current = null; }; }, []);
  React.useEffect(() => {
    const controller = new AbortController();
    setState(null); setError("");
    intranetAPI.handoffs(scope, sessionID, controller.signal).then((value) => { if (!controller.signal.aborted) setState(value); }).catch((reason) => { if (!controller.signal.aborted) setError(reason instanceof Error ? reason.message : String(reason)); });
    return () => controller.abort();
  }, [scope, sessionID, revision]);
  const choices = tasks.filter((row) => row.id !== String(state?.owner_task_id) && !state?.task_ids.includes(Number(row.id)));
  async function mutate(targetID: number, revoke: boolean) {
    const signal = lifetime.current?.signal;
    if (busy || !signal || signal.aborted) return;
    if (!window.confirm(t(revoke ? "Revoke this task's access to the selected session?" : "Explicitly share this session with the selected task? Target approvals are not inherited."))) return;
    setBusy(true); setError("");
    try { if (revoke) await intranetAPI.revokeHandoff(scope, sessionID, targetID, signal); else await intranetAPI.grantHandoff(scope, sessionID, targetID, signal); if (!signal.aborted) { setTarget(""); refresh(); } }
    catch (reason) { if (!signal.aborted) setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { if (!signal.aborted) setBusy(false); }
  }
  return <Sheet open onOpenChange={(open) => { if (!open && !busy) onClose(); }}><SheetContent className="overflow-y-auto sm:max-w-lg"><SheetHeader><SheetTitle>{t("Session handoff")} #{sessionID}</SheetTitle><SheetDescription>{t("Grant a task explicit session access. Passwords and network target approvals stay separate.")}</SheetDescription></SheetHeader><div className="space-y-4 p-4">
    {error && <p role="alert" className="break-all text-destructive text-sm">{error}</p>}
    {state && <><p className="text-sm">{t("Owner task")}: #{state.owner_task_id || "—"}</p><ul className="space-y-2">{state.task_ids.map((id) => <li key={id} className="flex items-center justify-between gap-3 text-sm"><span>#{id} {tasks.find((row) => row.id === String(id))?.name ?? ""}</span><Button size="sm" variant="outline" disabled={busy} onClick={() => void mutate(id, true)}>{t("Revoke access")}</Button></li>)}</ul><div className="flex gap-2"><Select value={target} onValueChange={setTarget} disabled={busy || !choices.length}><SelectTrigger className="min-w-0 flex-1"><SelectValue placeholder={t("Select a task")} /></SelectTrigger><SelectContent>{choices.map((row) => <SelectItem key={row.id} value={row.id}>#{row.id} · {row.name || row.description}</SelectItem>)}</SelectContent></Select><Button disabled={busy || !target} onClick={() => void mutate(Number(target), false)}>{t("Grant access")}</Button></div></>}
  </div></SheetContent></Sheet>;
}
