"use client";

import * as React from "react";
import { BookOpen, Download, HardDrive, Link2, Plus, RefreshCw, Save, Search, Trash2 } from "lucide-react";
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
import type { KBBackup, KBDocument, KBImportReport, KBOfflineStatus, KBShare, POCConfig, POCEntry, POCQuery, POCResult, POCStatus } from "@/lib/poc-types";

const emptyEntry = (): POCEntry => ({ code: "", title: "", category: "methodology", kind: "poc", polarity: "context", verified: false, content: "", manual: true });
const message = (error: unknown) => error instanceof Error ? error.message : t("POC operation failed");
const selectClass = "h-9 rounded-md border bg-background px-3 text-sm";
const downloadBytes = (bytes: number) => {
  const units = ["B", "KiB", "MiB", "GiB"];
  const unit = Math.min(3, Math.floor(Math.log2(Math.max(1, bytes)) / 10));
  return `${(bytes / 1024 ** unit).toLocaleString(undefined, { maximumFractionDigits: 1 })} ${units[unit]}`;
};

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
  const [download, setDownload] = React.useState<{ name: string; received: number; total?: number; active: boolean } | null>(null);
  const [error, setError] = React.useState("");
  const [offline,setOffline]=React.useState<KBOfflineStatus|null>(null);
  const [offlineQuery,setOfflineQuery]=React.useState("");
  const [offlineResults,setOfflineResults]=React.useState<KBDocument[]>([]);
  const [offlineDocument,setOfflineDocument]=React.useState<KBDocument|null>(null);
  const [cveResults,setCveResults]=React.useState<Record<string,unknown>[]>([]);
  const [trickestResults,setTrickestResults]=React.useState<Record<string,unknown>[]>([]);
  const [domainSkills,setDomainSkills]=React.useState<KBDocument[]>([]);
  const [backups,setBackups]=React.useState<KBBackup[]>([]);
  const [shares,setShares]=React.useState<KBShare[]>([]);
  const [shareToken,setShareToken]=React.useState("");
  const [remoteURL,setRemoteURL]=React.useState("");
  const [remoteToken,setRemoteToken]=React.useState("");
  const [importPlan,setImportPlan]=React.useState<KBImportReport|null>(null);
  const [importSource,setImportSource]=React.useState<"offline"|"file"|null>(null);
  const [restoreFile,setRestoreFile]=React.useState<File|null>(null);
  const [remotePlan,setRemotePlan]=React.useState<KBImportReport|null>(null);
  const [remotePreview,setRemotePreview]=React.useState("");
  const remoteSequence=React.useRef(0);

  const sequence = React.useRef(0);
  const load = React.useCallback(async () => {
    const current = ++sequence.current;
    setLoading(true); setError("");
    try {
      const [nextStatus, nextResult, nextConfig, resources] = await Promise.all([api.pocStatus(), api.pocSearch(query), api.pocConfig(), api.offlineStatus()]);
      if (current !== sequence.current) return;
      setStatus(nextStatus); setResult(nextResult); setConfig(nextConfig);setOffline(resources);
    } catch (failure) {
      if (current === sequence.current) setError(message(failure));
    } finally { if (current === sequence.current) setLoading(false); }
  }, [query]);
  React.useEffect(() => { void load(); return () => { sequence.current++; }; }, [load]);
  React.useEffect(()=>{void Promise.all([api.kbBackups(),api.kbShareList()]).then(([b,s])=>{setBackups(b);setShares(s)}).catch(()=>undefined)},[]);
  async function refreshTransfer(){const [b,s]=await Promise.all([api.kbBackups(),api.kbShareList()]);setBackups(b);setShares(s)}
  async function action(run: () => Promise<unknown>) {
    setBusy(true);
    try { await run(); await load(); }
    catch (failure) { toast.error(message(failure)); }
    finally { setBusy(false); }
  }
  async function downloadKnowledge(name?: string) {
    const filename = name ?? "openai-knowledge.json";
    setDownload({ name: filename, received: 0, active: true });
    const progress = (received: number, total?: number) => setDownload({ name: filename, received, total, active: true });
    try {
      if (name) await api.kbBackupDownload(name, progress);
      else await api.pocExport(true, progress);
      setDownload((current) => current ? { ...current, active: false } : null);
    } catch (failure) {
      setDownload(null);
      throw failure;
    }
  }
  async function openEntry(code: string) {
    await action(async () => { const entry = await api.pocGet(code); setEdit(entry); setEditingCode(entry.code); });
  }
  async function importFile(event: React.ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0]; event.target.value = "";
    if (!file) return;
    await action(async () => {
      if (file.size > 512 * 1024 * 1024) throw new Error(t("Knowledge restore is limited to 512 MiB"));
      if (file.size > 16 * 1024 * 1024) {
        const report=await api.kbRestore(file,true);
        setRestoreFile(file);setImportSource("file");setImportPlan(report);
        return;
      }
      const value = JSON.parse(await file.text());
      const entries = Array.isArray(value) ? value : value?.entries;
      if (!Array.isArray(entries)) throw new Error(t("POC import requires a JSON array or an entries object"));
      const reply = await api.pocImport(entries);
      setImportPlan(reply);setImportSource(null);setRestoreFile(null);
      toast.success(t("Imported {count} POC references; existing entries preserved", { count: reply.imported }));
    });
  }
  async function loadOffline(){const [resources,items]=await Promise.all([api.offlineStatus(),api.offlineSearch(offlineQuery)]);setOffline(resources);setOfflineResults(items);setOfflineDocument(null)}
  async function importOffline(dryRun:boolean){const report=await api.pocImportOffline(dryRun);setImportPlan(report);setImportSource(dryRun?"offline":null);setRestoreFile(null);if(!dryRun)toast.success(t("Imported {count} entries; existing codes preserved",{count:report.imported}));await load()}
  async function confirmImport(){
    if(importSource==="offline")return importOffline(false);
    if(importSource==="file"&&restoreFile){const report=await api.kbRestore(restoreFile,false);setImportPlan(report);setImportSource(null);setRestoreFile(null);toast.success(t("Imported {count} entries; existing codes preserved",{count:report.imported}));}
  }
  function changeRemote(value:string,token=false){remoteSequence.current++;setRemotePreview("");setRemotePlan(null);if(token)setRemoteToken(value);else setRemoteURL(value)}
  async function previewRemote(){const current=++remoteSequence.current;const url=remoteURL.trim(),token=remoteToken.trim();const report=await api.kbSync(url,token,true);if(current===remoteSequence.current){setRemotePlan(report);setRemotePreview(JSON.stringify([url,token]));}}
  async function syncRemote(){const url=remoteURL.trim(),token=remoteToken.trim();if(!remotePlan?.dry_run||remotePreview!==JSON.stringify([url,token]))return;const report=await api.kbSync(url,token,false);setRemotePlan(report);setRemotePreview("");setRemoteToken("");}
  function importReport(report:KBImportReport){return <div className="rounded-md border p-3 text-sm"><p>{t("Import preview")}: {report.imported} {t("new")}, {report.existing_count} {t("existing preserved")}, {report.invalid} {t("invalid")}, {report.missing_content} {t("without body")}</p>{report.errors.length>0&&<ul className="mt-2 max-h-32 list-disc overflow-auto pl-5 text-xs">{report.errors.map((issue,index)=><li key={`${issue.index}-${index}`}>#{issue.index+1} {issue.code}: {issue.error}</li>)}</ul>}</div>}

  async function createShare(){const name=window.prompt(t("Name this read-only export link"));if(!name?.trim())return;const created=await api.kbShareCreate(name.trim(),60);setShareToken(created.token);await refreshTransfer()}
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
      <Card><CardHeader><CardTitle className="flex items-center gap-2"><HardDrive className="size-4"/>{t("Offline reference resources")}</CardTitle><CardDescription>{t(offline?.notice ?? "Offline corpus is optional and is never auto-imported or executed.")}</CardDescription></CardHeader><CardContent className="space-y-4">
        <div className="flex flex-wrap gap-3 text-sm"><Badge variant="outline">{t("Offline CVE")}: {offline?.cve_available ? offline.cve_count : t("not installed")}</Badge><Badge variant="outline">{t("TGSEC corpus")}: {offline?.corpus_available ? offline.corpus_count : t("not installed")}</Badge><Badge variant="outline">{t("Trickest CVE/PoC")}: {offline?.trickest_available?offline.trickest_count:t("not installed")}</Badge><Badge variant="outline">{t("V0.5 domain skills")}: {offline?.skills_available?offline.skills_count:t("not installed")}</Badge><Badge variant="outline">{t("V0.5 Nuclei templates")}: {offline?.nuclei_templates_count??t("not installed")}</Badge>
          <Button variant="outline" onClick={()=>void action(loadOffline)} disabled={busy||!offlineQuery.trim()||!offline?.corpus_available}><Search className="size-4"/>{t("Search offline corpus")}</Button>
          <Button variant="outline" onClick={()=>void action(async()=>{const items=await api.offlineCVE(offlineQuery);setCveResults(items)})} disabled={busy||!offlineQuery.trim()||!offline?.cve_available}><Search className="size-4"/>{t("Search offline CVE")}</Button>
          <Button variant="outline" onClick={()=>void action(async()=>setDomainSkills(await api.offlineDomainSkills(offlineQuery)))} disabled={busy||!offlineQuery.trim()||!offline?.skills_available}><Search className="size-4"/>{t("Search V0.5 skills")}</Button>
          <Button variant="outline" onClick={()=>void action(async()=>setTrickestResults(await api.offlineTrickestSearch(offlineQuery)))} disabled={busy||!offlineQuery.trim()||!offline?.trickest_available}><Search className="size-4"/>{t("Search Trickest")}</Button>
          <Button variant="outline" onClick={()=>void action(()=>importOffline(true))} disabled={busy||!offline?.knowledge_available}><RefreshCw className="size-4"/>{t("Preview knowledge import")}</Button>
          <Button variant="outline" onClick={()=>void action(()=>downloadKnowledge())} disabled={busy}><Download className="size-4"/>{t("Export knowledge JSON")}</Button>
        </div>
        <div className="flex flex-wrap gap-2"><Input className="min-w-48 flex-1" aria-label={t("Offline query")} value={offlineQuery} onChange={e=>setOfflineQuery(e.target.value)} placeholder={t("CVE ID, product, or corpus terms")}/>
          <Button onClick={()=>void action(loadOffline)} disabled={busy||!offlineQuery.trim()||!offline?.corpus_available}>{t("Search corpus")}</Button>
          <Button variant="outline" onClick={()=>void action(()=>api.kbBackupCreate().then(refreshTransfer))} disabled={busy}>{t("Create backup")}</Button>
          <Button variant="outline" onClick={()=>void action(createShare)} disabled={busy}>{t("Create 60-minute read-only share")}</Button>
        </div>
        {download && <div className="space-y-1 rounded-md border p-3 text-sm" aria-busy={download.active}>
          <div className="flex flex-wrap items-center justify-between gap-2" role="status" aria-live="polite">
            <span>{download.active ? t("Downloading knowledge") : t("Knowledge download complete")}</span>
            <span className="font-mono text-xs">{downloadBytes(download.received)}{download.total ? ` / ${downloadBytes(download.total)} · ${Math.min(100, Math.round(download.received / download.total * 100))}%` : ""}</span>
          </div>
          <progress id="kb-download-progress" className="h-2 w-full accent-primary" aria-label={t("Knowledge download progress")} max={download.total ?? 1} value={download.total ? Math.min(download.received, download.total) : download.active ? undefined : 1} />
          <p className="break-all text-muted-foreground text-xs">{download.name}</p>
        </div>}
        {importPlan&&<div>{importReport(importPlan)}{importPlan.dry_run&&importSource&&<Button className="mt-2" disabled={busy} onClick={()=>{if(window.confirm(t("Import valid entries now? Existing same-code records will remain unchanged.")))void action(confirmImport)}}>{t("Import valid entries")}</Button>}</div>}
        {offlineResults.length>0&&<div className="max-h-60 space-y-2 overflow-auto rounded-md border p-2">{offlineResults.map(doc=><button type="button" key={doc.id} className="block w-full rounded p-2 text-left hover:bg-muted" onClick={()=>void action(async()=>setOfflineDocument(await api.offlineDocument(doc.id)))}><span className="font-medium">{doc.title}</span><span className="block text-xs text-muted-foreground">{doc.path} · {doc.snippet}</span></button>)}</div>}
        {domainSkills.length>0&&<div className="max-h-60 space-y-2 overflow-auto rounded-md border p-2">{domainSkills.map(doc=><button type="button" key={doc.id} className="block w-full rounded p-2 text-left hover:bg-muted" onClick={()=>void action(async()=>setOfflineDocument(await api.offlineDomainSkill(doc.id)))}><span className="font-medium">{doc.title}</span><span className="block truncate text-xs text-muted-foreground">{doc.path} · {doc.snippet}</span></button>)}</div>}
        {trickestResults.length>0&&<pre className="max-h-60 overflow-auto rounded-md border p-3 text-xs">{JSON.stringify(trickestResults,null,2)}</pre>}
        {cveResults.length>0&&<pre className="max-h-60 overflow-auto rounded-md border p-3 text-xs">{JSON.stringify(cveResults,null,2)}</pre>}
        {offlineDocument&&<article className="max-h-80 overflow-auto rounded-md border p-3"><p className="font-medium">{offlineDocument.title}</p><p className="text-xs text-muted-foreground">{offlineDocument.path} · SHA-256 {offlineDocument.sha256}</p><pre className="mt-2 whitespace-pre-wrap text-xs">{offlineDocument.content}</pre></article>}
        {shareToken&&<div><Label>{t("Copy this token now; it is shown once and only exports the knowledge library")}</Label><Textarea readOnly value={shareToken} onFocus={e=>e.currentTarget.select()}/><Button variant="outline" onClick={()=>setShareToken("")}>{t("Hide token")}</Button></div>}
        {remoteURL&&<div className="space-y-2"><div className="grid gap-2 sm:grid-cols-2"><Input value={remoteURL} onChange={e=>changeRemote(e.target.value)} placeholder="https://remote.example/api/kb/export" aria-label={t("Remote export URL")}/><Input type="password" autoComplete="off" value={remoteToken} onChange={e=>changeRemote(e.target.value,true)} placeholder={t("Read-only export token")} aria-label={t("Remote export token")}/><Button variant="outline" disabled={busy||!remoteURL.trim()||!remoteToken.trim()} onClick={()=>void action(previewRemote)}>{t("Preview remote sync")}</Button><Button disabled={busy||!remotePlan?.dry_run||remotePreview!==JSON.stringify([remoteURL.trim(),remoteToken.trim()])} onClick={()=>{if(window.confirm(t("Import valid remote entries now? Existing same-code records remain unchanged.")))void action(syncRemote)}}>{t("Sync remote library")}</Button></div>{remotePlan&&importReport(remotePlan)}</div>}
        {(backups.length>0||shares.length>0)&&<div className="space-y-1 text-xs"><p className="font-medium">{t("Backups and share links")}</p>{backups.map(b=><div key={b.name} className="flex flex-wrap items-center gap-2"><span>{b.name} · {Math.round(b.size/1024)} KiB</span><Button size="sm" variant="outline" disabled={busy} onClick={()=>void action(()=>downloadKnowledge(b.name))}>{t("Download")}</Button><Button size="sm" variant="destructive" onClick={()=>{if(window.confirm(t("Delete this backup?")))void action(()=>api.kbBackupDelete(b.name).then(refreshTransfer))}}>{t("Delete")}</Button></div>)}{shares.map(sh=><div key={sh.id} className="flex items-center gap-2"><span>{sh.name} · expires {new Date(sh.expires_at).toLocaleString()}</span>{!sh.revoked&&<Button size="sm" variant="outline" onClick={()=>void action(()=>api.kbShareRevoke(sh.id).then(refreshTransfer))}>{t("Revoke")}</Button>}</div>)}</div>}
        <Button variant="ghost" size="sm" onClick={()=>{changeRemote(remoteURL?"":"https://");setRemoteToken("")} }><Link2 className="size-4"/>{remoteURL?t("Hide remote sync"):t("Remote read-only sync")}</Button>
      </CardContent></Card>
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
          {rows.map((entry) => <tr key={entry.code} className="border-b"><td className="p-2"><button type="button" className="text-left hover:underline" disabled={busy} onClick={() => void openEntry(entry.code)}>{entry.title}<span className="block text-muted-foreground text-xs">{entry.code}</span></button></td><td className="p-2">{entry.category}</td><td className="p-2"><Badge variant="outline">{entry.polarity}</Badge></td><td className="p-2">{entry.verified ? t("Verified") : t("Unverified")}</td><td className="p-2">{entry.hit_count ?? 0}</td></tr>)}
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
        <div className="flex flex-wrap items-center gap-3"><Label htmlFor="poc-import">{t("Import JSON")}</Label><Input id="poc-import" className="max-w-sm" type="file" accept=".json,application/json" disabled={busy} onChange={(event) => void importFile(event)} /><Button variant="outline" disabled={busy || !status?.legacy_import_configured} onClick={() => void action(async () => { const reply = await api.pocImport(); setImportPlan(reply);setImportSource(null);setRestoreFile(null);toast.success(t("Imported {count} POC references; existing entries preserved", { count: reply.imported })); })}><Download className="size-4" />{t("Import configured legacy knowledge.db")}</Button></div>
        <div className="flex flex-wrap items-center gap-2"><Label htmlFor="poc-task">{t("Task ID")}</Label><Input id="poc-task" className="w-32" inputMode="numeric" value={taskID} onChange={(event) => setTaskID(event.target.value)} /><Button variant="outline" disabled={busy || !/^[1-9]\d*$/.test(taskID)} onClick={() => void action(async () => { const reply = await api.pocCapture(taskID); toast.success(t("Captured {count} verified finding references", { count: reply.captured })); })}>{t("Capture verified findings")}</Button></div>
      </CardContent></Card>
    </div>
  );
}
