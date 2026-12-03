"use client";

import * as React from "react";
import { Database, RefreshCw, Search, Square } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { cveAPI, type CVEAutoSync, type CVEEntry, type CVEQuery, type CVEStatus, type CVESync } from "@/lib/cve-api";
import { cveLabel as label } from "@/lib/cve-labels";

const emptyQuery = (): CVEQuery => ({ q: "", vendor: "", product: "", year: "", offset: 0 });
const selectClass = "h-9 rounded-md border bg-background px-3 text-sm";
const errorMessage = (error: unknown) => error instanceof Error ? error.message : String(error);

export default function CVELibraryPage() {
  const [status, setStatus] = React.useState<CVEStatus | null>(null);
  const [sync, setSync] = React.useState<CVESync | null>(null);
  const [auto, setAuto] = React.useState<CVEAutoSync | null>(null);
  const [draft, setDraft] = React.useState(emptyQuery);
  const [query, setQuery] = React.useState(emptyQuery);
  const [rows, setRows] = React.useState<CVEEntry[]>([]);
  const [days, setDays] = React.useState("0");
  const [busy, setBusy] = React.useState(false);
  const [loading, setLoading] = React.useState(false);
  const [error, setError] = React.useState("");
  const sequence = React.useRef(0);
  const metadataSequence = React.useRef(0);
  const refresh = React.useCallback(async () => {
    const current = ++metadataSequence.current;
    const [nextStatus, nextSync, nextAuto] = await Promise.all([cveAPI.status(), cveAPI.syncStatus(), cveAPI.autoSync()]);
    if (current !== metadataSequence.current) return;
    setStatus(nextStatus); setSync(nextSync); setAuto(nextAuto);
  }, []);
  React.useEffect(() => { void refresh().catch(failure => setError(errorMessage(failure))); return () => { metadataSequence.current++; }; }, [refresh]);
  React.useEffect(() => {
    if (!sync?.running) return;
    const interval = window.setInterval(() => { void refresh().catch(failure => setError(errorMessage(failure))); }, 2000);
    return () => window.clearInterval(interval);
  }, [sync?.running, refresh]);
  React.useEffect(() => {
    if (!status?.enabled) return;
    const current = ++sequence.current;
    setLoading(true); setError("");
    void cveAPI.search(query).then(result => { if (current === sequence.current) setRows(result.items); })
      .catch(failure => { if (current === sequence.current) setError(errorMessage(failure)); })
      .finally(() => { if (current === sequence.current) setLoading(false); });
    return () => { sequence.current++; };
  }, [query, status?.enabled, sync?.last_at]);
  async function action(run: () => Promise<unknown>) {
    setBusy(true);
    try { await run(); await refresh(); }
    catch (failure) { toast.error(errorMessage(failure)); }
    finally { setBusy(false); }
  }
  const years = Object.keys(status?.years ?? {}).sort((a, b) => Number(b) - Number(a));
  return <div className="flex flex-col gap-4 p-4 lg:p-6">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div><h1 className="flex items-center gap-2 text-2xl font-semibold"><Database className="size-6" />{label("title")}</h1><p className="mt-1 text-sm text-muted-foreground">{label("notice")}</p></div>
      <Button variant="outline" onClick={() => void action(refresh)} disabled={busy}><RefreshCw className="size-4" />{label("refresh")}</Button>
    </div>
    {error && <p role="alert" className="rounded-md border border-destructive/30 p-3 text-sm text-destructive">{error}</p>}
    <div className="grid gap-3 sm:grid-cols-2">
      <Card><CardContent className="pt-5"><p className="text-sm text-muted-foreground">{label("total")}</p><p className="text-2xl font-semibold">{status?.total.toLocaleString() ?? "—"}</p><Badge className="mt-2" variant="outline">{label(status?.source === "managed" ? "managed" : "offline")}</Badge></CardContent></Card>
      <Card><CardContent className="pt-5"><p className="text-sm text-muted-foreground">{label("last")}</p><p className="mt-2 break-words text-sm">{status?.last_success ? new Date(status.last_success).toLocaleString() : label("never")}</p></CardContent></Card>
    </div>
    <Card><CardHeader><CardTitle>{label("sync")}</CardTitle><CardDescription>{!status?.enabled ? label("absent") : label("notice")}</CardDescription></CardHeader><CardContent className="space-y-4">
      <div className="flex flex-wrap items-end gap-3"><div className="space-y-1"><Label htmlFor="cve-window">{label("window")}</Label><select id="cve-window" className={`${selectClass} block`} value={days} onChange={event => setDays(event.target.value)} disabled={busy || sync?.running}><option value="0">{label("checkpoint")}</option>{[2, 7, 30, 90, 120].map(count => <option key={count} value={count}>{label("days", { count })}</option>)}</select></div>
        <Button onClick={() => void action(() => cveAPI.start(Number(days)))} disabled={busy || sync?.running}><RefreshCw className={`size-4 ${sync?.running ? "animate-spin" : ""}`} />{label("sync")}</Button>
        <Button variant="outline" onClick={() => void action(cveAPI.stop)} disabled={busy || !sync?.running}><Square className="size-4" />{label("stop")}</Button>
      </div>
      <div className="flex items-center gap-3"><Switch id="cve-autosync" checked={auto?.enabled ?? false} disabled={busy || !auto || Boolean(auto.override)} onCheckedChange={enabled => void action(() => cveAPI.setAutoSync(enabled))} /><Label htmlFor="cve-autosync">{label("auto")}</Label>{auto?.override && <Badge variant="outline">{label("override")}</Badge>}</div>
      <div aria-live="polite" className="space-y-1 text-sm"><p>{label(sync?.running ? "running" : sync?.stopped ? "stopped" : "idle")}</p>{sync?.last && <p>{label("progress", { fetched: sync.last.fetched, written: sync.last.written, skipped: sync.last.skipped })}</p>}{sync?.last_error && <p className="break-words text-destructive">{sync.last_error}</p>}</div>
    </CardContent></Card>
    <Card><CardContent className="pt-5"><form className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5" onSubmit={event => { event.preventDefault(); setQuery({ ...draft, offset: 0 }); }}>
      {(["q", "vendor", "product"] as const).map(key => <div className="space-y-1" key={key}><Label htmlFor={`cve-${key}`}>{label(key === "q" ? "query" : key)}</Label><Input id={`cve-${key}`} value={draft[key]} onChange={event => setDraft(current => ({ ...current, [key]: event.target.value }))} /></div>)}
      <div className="space-y-1"><Label htmlFor="cve-year">{label("year")}</Label><select id="cve-year" value={draft.year} onChange={event => setDraft(current => ({ ...current, year: event.target.value }))} className={`${selectClass} w-full`}><option value="">{label("year")}</option>{years.map(year => <option key={year} value={year}>{year} ({status?.years?.[year]})</option>)}</select></div>
      <Button className="self-end" disabled={loading || !status?.enabled}><Search className="size-4" />{label("search")}</Button>
    </form></CardContent></Card>
    <div className="space-y-3" aria-busy={loading}>{rows.map(row => <Card key={row.id}><CardHeader><CardTitle className="flex flex-wrap items-center justify-between gap-2 text-base"><span>{row.id}</span><Badge variant="outline">{row.published || row.year}</Badge></CardTitle><CardDescription className="break-words">{[row.vendor, row.products].filter(Boolean).join(" · ")}</CardDescription></CardHeader><CardContent><p className="whitespace-pre-wrap break-words text-sm">{row.description}</p><div className="mt-3 flex flex-wrap gap-x-4 gap-y-2 text-sm">{row.refs.filter(url => /^https?:\/\//i.test(url)).map(url => <a key={url} href={url} target="_blank" rel="noopener noreferrer" className="max-w-full truncate text-primary underline">{url}</a>)}</div></CardContent></Card>)}</div>
    {status?.enabled && !loading && rows.length === 0 && <p className="p-4 text-center text-sm text-muted-foreground">{label("empty")}</p>}
    <div className="flex justify-end gap-2"><Button variant="outline" disabled={loading || query.offset === 0} onClick={() => setQuery(current => ({ ...current, offset: Math.max(0, current.offset - 50) }))}>{label("previous")}</Button><Button variant="outline" disabled={loading || rows.length < 50} onClick={() => setQuery(current => ({ ...current, offset: current.offset + 50 }))}>{label("next")}</Button></div>
  </div>;
}
