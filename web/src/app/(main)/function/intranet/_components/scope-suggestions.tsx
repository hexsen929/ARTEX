"use client";

import * as React from "react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { t } from "@/i18n";
import { intranetAPI, type IntranetScope, type ReconScopeSuggestion } from "@/lib/intranet-api";
import { setVisibleInterval } from "@/lib/polling";

export function ScopeSuggestions({ scope }: { scope: IntranetScope }) {
  const [rows, setRows] = React.useState<ReconScopeSuggestion[]>([]);
  const [error, setError] = React.useState("");
  const [busy, setBusy] = React.useState<number | null>(null);
  const [revision, refresh] = React.useReducer((value: number) => value + 1, 0);
  const lifecycle = React.useRef<AbortController | null>(null);
  React.useEffect(() => {
    const controller = new AbortController(); lifecycle.current = controller;
    let sequence = 0;
    async function load() {
      const request = ++sequence;
      try {
        const items = await intranetAPI.pendingScope(scope, controller.signal);
        if (!controller.signal.aborted && sequence === request) { setRows(items); setError(""); }
      } catch (reason) {
        if (!controller.signal.aborted && sequence === request) setError(reason instanceof Error ? reason.message : String(reason));
      }
    }
    void load();
    const stop = setVisibleInterval(() => { void load(); }, 10000);
    return () => { controller.abort(); lifecycle.current = null; stop(); };
  }, [scope, revision]);
  async function decide(row: ReconScopeSuggestion, action: "approve" | "dismiss") {
    const signal = lifecycle.current?.signal;
    if (busy !== null || !signal || signal.aborted) return;
    if (action === "approve" && !window.confirm(t("Add {network} to this task's coverage? Network target pins still require separate approval.", { network: row.network }))) return;
    setBusy(row.id); setError("");
    try { await intranetAPI.decideScope(scope, row.id, action, signal); if (!signal.aborted) refresh(); }
    catch (reason) { if (!signal.aborted) setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { if (!signal.aborted) setBusy(null); }
  }
  return <Card data-testid="recon-scope-suggestions"><CardHeader><CardTitle>{t("Discovered coverage networks")}</CardTitle><CardDescription>{t("Passive observations propose coverage only. Approving a network does not approve target connections or copy target pins.")}</CardDescription></CardHeader><CardContent className="space-y-3">
    {error && <p role="alert" className="break-all text-destructive text-sm">{error}</p>}
    <Button size="sm" variant="outline" disabled={busy !== null} onClick={refresh}>{t("Refresh")}</Button>
    {!rows.length ? <p className="text-muted-foreground text-sm">{t("No pending coverage networks. Run passive recon from a task-owned session to record observations.")}</p> : <div className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>{t("Network")}</TableHead><TableHead>{t("Observed addresses")}</TableHead><TableHead>{t("Observations")}</TableHead><TableHead>{t("Actions")}</TableHead></TableRow></TableHeader><TableBody>{rows.map((row) => <TableRow key={row.id}><TableCell className="font-mono">{row.network}</TableCell><TableCell className="max-w-80 whitespace-normal break-all font-mono text-xs">{row.sample_ips.join(", ")}</TableCell><TableCell>{row.hits}</TableCell><TableCell><div className="flex gap-2"><Button size="sm" disabled={busy !== null} onClick={() => void decide(row, "approve")}>{t("Add to coverage")}</Button><Button size="sm" variant="outline" disabled={busy !== null} onClick={() => void decide(row, "dismiss")}>{t("Dismiss")}</Button></div></TableCell></TableRow>)}</TableBody></Table></div>}
  </CardContent></Card>;
}
