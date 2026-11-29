"use client";

import * as React from "react";
import { BookOpen, Download, Plus, RefreshCw, Save, Search, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { POCConfig, POCEntry, POCQuery, POCResult, POCStatus } from "@/lib/poc-types";

const emptyEntry = (): POCEntry => ({ code: "", title: "", category: "methodology", kind: "poc", polarity: "context", verified: false, content: "", manual: true });
const message = (error: unknown) => error instanceof Error ? error.message : t("POC operation failed");
const selectClass = "h-9 rounded-md border bg-background px-3 text-sm";

export default function POCLibraryPage() {
  const [status, setStatus] = React.useState<POCStatus | null>(null);
  const [config, setConfig] = React.useState<POCConfig | null>(null);
  const [result, setResult] = React.useState<POCResult | null>(null);
  const [draft, setDraft] = React.useState<POCQuery>({ q: "", category: "", polarity: "", verified: "" });
  const [query, setQuery] = React.useState<POCQuery>({ limit: 100 });
  const [edit, setEdit] = React.useState<POCEntry | null>(null);
  const [editingCode, setEditingCode] = React.useState("");
  const [taskID, setTaskID] = React.useState("");
  const [loading, setLoading] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const sequence = React.useRef(0);
  const load = React.useCallback(async () => {
    const current = ++sequence.current;
    setLoading(true); setError("");
    try {
      const [nextStatus, nextResult, nextConfig] = await Promise.all([api.pocStatus(), api.pocSearch(query), api.pocConfig()]);
      if (current !== sequence.current) return;
      setStatus(nextStatus); setResult(nextResult); setConfig(nextConfig);
    } catch (failure) {
      if (current === sequence.current) setError(message(failure));
    } finally { if (current === sequence.current) setLoading(false); }
  }, [query]);
  React.useEffect(() => { void load(); return () => { sequence.current++; }; }, [load]);
  async function action(run: () => Promise<unknown>) {
    setBusy(true);
    try { await run(); await load(); }
    catch (failure) { toast.error(message(failure)); }
    finally { setBusy(false); }
  }
  async function openEntry(code: string) {
    await action(async () => { const entry = await api.pocGet(code); setEdit(entry); setEditingCode(entry.code); });
  }
  async function importFile(event: React.ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0]; event.target.value = "";
    if (!file) return;
    await action(async () => {
      if (file.size > 500000) throw new Error(t("POC JSON imports are limited to 500 KB per batch"));
      const value = JSON.parse(await file.text());
      const entries = Array.isArray(value) ? value : value?.entries;
      if (!Array.isArray(entries)) throw new Error(t("POC import requires a JSON array or an entries object"));
      const reply = await api.pocImport(entries);
      toast.success(t("Imported {count} POC references; existing entries preserved", { count: reply.imported }));
    });
  }
  const rows = result ? [...result.ammo, ...result.playbook, ...result.negative] : [];
  const fields = [
    ["component", "Component"], ["versions", "Versions"], ["cve", "CVE"], ["tags", "Tags"],
    ["language", "Language"], ["source", "Source"], ["source_url", "Source URL"],
  ] as const;
  return (
    <div className="flex flex-col gap-4 p-4 lg:p-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div><h1 className="flex items-center gap-2 font-semibold text-2xl"><BookOpen className="size-6" />{t("POC library")}</h1>
          <p className="mt-1 text-muted-foreground text-sm">{t("Reusable POC references, methodology and conditional negative evidence")}</p></div>
        <div className="flex gap-2">
          <Button variant="outline" onClick={() => void load()} disabled={loading}><RefreshCw className="size-4" />{t("Refresh")}</Button>
          <Button onClick={() => { setEditingCode(""); setEdit(emptyEntry()); }}><Plus className="size-4" />{t("Add POC reference")}</Button>
        </div>
      </div>
      <p className="text-muted-foreground text-sm">{t("Verification labels describe the original evidence, not the current target. Stored code is not executed.")}</p>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        {[["POC references", status?.total], ["Verified references", status?.verified], ["Negative references", status?.negative], ["Reference reuses", status?.reused]].map(([label, value]) => (
          <Card key={String(label)}><CardContent className="pt-4"><p className="text-muted-foreground text-sm">{t(String(label))}</p><p className="font-semibold text-2xl">{value ?? "—"}</p></CardContent></Card>
        ))}
      </div>
      <Card><CardHeader><CardTitle>{t("POC retrieval settings")}</CardTitle></CardHeader><CardContent className="flex flex-wrap gap-6">
        <div className="flex items-center gap-2"><Switch id="poc-preflight" checked={config?.preflight ?? false} disabled={!config || busy} onCheckedChange={(preflight) => void action(() => api.pocSaveConfig({ preflight }))} /><Label htmlFor="poc-preflight">{t("Prefetch references for bound Planner and Worker roles")}</Label></div>
        <div className="flex items-center gap-2"><Switch id="poc-backfill" checked={config?.backfill ?? false} disabled={!config || busy} onCheckedChange={(backfill) => void action(() => api.pocSaveConfig({ backfill }))} /><Label htmlFor="poc-backfill">{t("Capture new verified findings as references")}</Label></div>
        <p className="w-full text-muted-foreground text-xs">{t("Both settings start disabled. Automatic capture starts when enabled and preserves finding evidence versions.")}</p>
      </CardContent></Card>
      <Card><CardHeader><CardTitle>{t("Search POC references")}</CardTitle></CardHeader><CardContent>
        <form className="flex flex-wrap gap-2" onSubmit={(event) => { event.preventDefault(); setQuery({ ...draft, limit: 100 }); }}>
          <Input className="min-w-48 flex-1" aria-label={t("POC keywords")} placeholder={t("POC keywords")} value={draft.q ?? ""} onChange={(event) => setDraft({ ...draft, q: event.target.value })} />
          <select className={selectClass} aria-label={t("Category")} value={draft.category ?? ""} onChange={(event) => setDraft({ ...draft, category: event.target.value })}><option value="">{t("All categories")}</option>{status?.categories.map((category) => <option key={category} value={category}>{category}</option>)}</select>
          <select className={selectClass} aria-label={t("Polarity")} value={draft.polarity ?? ""} onChange={(event) => setDraft({ ...draft, polarity: event.target.value })}><option value="">{t("All polarities")}</option>{["positive", "context", "negative"].map((value) => <option key={value} value={value}>{value}</option>)}</select>
          <select className={selectClass} aria-label={t("Verification")} value={draft.verified ?? ""} onChange={(event) => setDraft({ ...draft, verified: event.target.value })}><option value="">{t("All verification labels")}</option><option value="true">{t("Verified")}</option><option value="false">{t("Unverified")}</option></select>
          <Button type="submit" disabled={loading}><Search className="size-4" />{t("Search")}</Button>
        </form>
        {error && <p role="alert" className="mt-3 text-destructive text-sm">{error}</p>}
        <div className="mt-4 overflow-x-auto"><table className="w-full text-left text-sm"><thead><tr className="border-b"><th className="p-2">{t("Title")}</th><th className="p-2">{t("Category")}</th><th className="p-2">{t("Polarity")}</th><th className="p-2">{t("Verification")}</th><th className="p-2">{t("Reference reuses")}</th></tr></thead><tbody>
          {rows.map((entry) => <tr key={entry.code} className="border-b"><td className="p-2"><button className="text-left hover:underline" disabled={busy} onClick={() => void openEntry(entry.code)}>{entry.title}<span className="block text-muted-foreground text-xs">{entry.code}</span></button></td><td className="p-2">{entry.category}</td><td className="p-2"><Badge variant="outline">{entry.polarity}</Badge></td><td className="p-2">{entry.verified ? t("Verified") : t("Unverified")}</td><td className="p-2">{entry.hit_count ?? 0}</td></tr>)}
        </tbody></table></div>
        {!loading && !error && rows.length === 0 && <p className="py-6 text-center text-muted-foreground text-sm">{t("No POC references match these filters")}</p>}
        {loading && <p className="py-3 text-muted-foreground text-sm">{t("Loading...")}</p>}
      </CardContent></Card>
      {edit && <Card><CardHeader><CardTitle>{editingCode ? t("Edit POC reference") : t("Add POC reference")}</CardTitle><CardDescription>{t("Keep applicability, provenance and verification evidence with the reference.")}</CardDescription></CardHeader><CardContent className="space-y-4">
        <div className="grid gap-3 md:grid-cols-2">
          <div><Label htmlFor="poc-code">{t("Stable code")}</Label><Input id="poc-code" value={edit.code} disabled={!!editingCode} placeholder={t("Generated from title when empty")} onChange={(event) => setEdit({ ...edit, code: event.target.value })} /></div>
          <div><Label htmlFor="poc-title">{t("Title")}</Label><Input id="poc-title" value={edit.title} onChange={(event) => setEdit({ ...edit, title: event.target.value })} /></div>
          <div className="flex flex-wrap gap-2"><Label htmlFor="poc-category">{t("Category")}</Label><select id="poc-category" className={selectClass} value={edit.category} onChange={(event) => setEdit({ ...edit, category: event.target.value })}>{(status?.categories ?? ["methodology"]).map((category) => <option key={category} value={category}>{category}</option>)}</select><Label htmlFor="poc-kind">{t("Kind")}</Label><select id="poc-kind" className={selectClass} value={edit.kind ?? "poc"} onChange={(event) => setEdit({ ...edit, kind: event.target.value })}>{(status?.kinds ?? ["poc"]).map((kind) => <option key={kind} value={kind}>{kind}</option>)}</select></div>
          <div className="flex items-center gap-2"><Label htmlFor="poc-polarity">{t("Polarity")}</Label><select id="poc-polarity" className={selectClass} value={edit.polarity ?? "context"} onChange={(event) => setEdit({ ...edit, polarity: event.target.value })}>{["positive", "context", "negative"].map((value) => <option key={value} value={value}>{value}</option>)}</select><Switch id="poc-verified" checked={edit.verified ?? false} onCheckedChange={(verified) => setEdit({ ...edit, verified })} /><Label htmlFor="poc-verified">{t("Verified")}</Label></div>
          {fields.map(([key, label]) => <div key={key}><Label htmlFor={`poc-${key}`}>{t(label)}</Label><Input id={`poc-${key}`} value={String(edit[key] ?? "")} onChange={(event) => setEdit({ ...edit, [key]: event.target.value })} /></div>)}
        </div>
        {([["description", "Applicability"], ["verified_note", "Verification evidence"], ["usage", "Usage"], ["content", "POC content"]] as const).map(([key, label]) => <div key={key}><Label htmlFor={`poc-${key}`}>{t(label)}</Label><Textarea id={`poc-${key}`} className={key === "content" ? "min-h-60 font-mono text-xs" : "min-h-20"} value={edit[key] ?? ""} onChange={(event) => setEdit({ ...edit, [key]: event.target.value })} /></div>)}
        {edit.source_finding_id ? <p className="text-muted-foreground text-xs">{t("Source finding {id}, evidence version {version}", { id: edit.source_finding_id, version: edit.source_evidence_version ?? 0 })}</p> : null}
        <div className="flex gap-2"><Button disabled={busy || !edit.title.trim()} onClick={() => void action(async () => { const saved = await api.pocSave(edit); const entry = await api.pocGet(saved.code); setEdit(entry); setEditingCode(entry.code); toast.success(t("POC reference saved")); })}><Save className="size-4" />{t("Save")}</Button>
          <Button variant="outline" onClick={() => setEdit(null)}>{t("Close")}</Button>
          {!!editingCode && <Button variant="destructive" disabled={busy} onClick={() => { if (window.confirm(t("Delete this POC reference?"))) void action(async () => { await api.pocDelete(editingCode); setEdit(null); setEditingCode(""); }); }}><Trash2 className="size-4" />{t("Delete")}</Button>}</div>
      </CardContent></Card>}
      <Card><CardHeader><CardTitle>{t("Import and capture POC references")}</CardTitle><CardDescription>{t("Imports preserve existing same-code entries and never execute stored code.")}</CardDescription></CardHeader><CardContent className="space-y-4">
        <div className="flex flex-wrap items-center gap-3"><Label htmlFor="poc-import">{t("Import JSON")}</Label><Input id="poc-import" className="max-w-sm" type="file" accept=".json,application/json" disabled={busy} onChange={(event) => void importFile(event)} /><Button variant="outline" disabled={busy || !status?.legacy_import_configured} onClick={() => void action(async () => { const reply = await api.pocImport(); toast.success(t("Imported {count} POC references; existing entries preserved", { count: reply.imported })); })}><Download className="size-4" />{t("Import configured legacy knowledge.db")}</Button></div>
        <div className="flex flex-wrap items-center gap-2"><Label htmlFor="poc-task">{t("Task ID")}</Label><Input id="poc-task" className="w-32" inputMode="numeric" value={taskID} onChange={(event) => setTaskID(event.target.value)} /><Button variant="outline" disabled={busy || !/^[1-9]\d*$/.test(taskID)} onClick={() => void action(async () => { const reply = await api.pocCapture(taskID); toast.success(t("Captured {count} verified finding references", { count: reply.captured })); })}>{t("Capture verified findings")}</Button></div>
      </CardContent></Card>
    </div>
  );
}
