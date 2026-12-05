"use client";

import * as React from "react";
import { BookOpen, FileUp, Plus, RefreshCw, Save, Search, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { ReferenceConfig, ReferenceDocument, ReferenceInfo, ReferenceResult } from "@/lib/reference-types";

const failure = (error: unknown) => t(error instanceof Error ? error.message : "Reference operation failed");
function taskScope(raw: string): number {
  const id = Number(raw);
  if (!/^\d+$/.test(raw) || !Number.isSafeInteger(id) || id < 0) throw new Error(t("Enter a task ID, or 0 for global documents"));
  return id;
}
const emptyDocument = (id: number): ReferenceDocument => ({ id: 0, task_id: id, title: "", category: "", content: "", file_name: "", version: 0, bytes: 0, chunks: 0, indexed: false });

export default function ReferenceLibraryPage() {
  const [scopeDraft, setScopeDraft] = React.useState("0");
  const [scope, setScope] = React.useState({ task: 0, all: false });
  const [documents, setDocuments] = React.useState<ReferenceDocument[]>([]);
  const [info, setInfo] = React.useState<ReferenceInfo | null>(null);
  const [config, setConfig] = React.useState<ReferenceConfig | null>(null);
  const [apiKey, setAPIKey] = React.useState("");
  const [clearKey, setClearKey] = React.useState(false);
  const [edit, setEdit] = React.useState<ReferenceDocument | null>(null);
  const [query, setQuery] = React.useState("");
  const [result, setResult] = React.useState<ReferenceResult | null>(null);
  const [busy, setBusy] = React.useState(false);
  const [loading, setLoading] = React.useState(false);
  const [error, setError] = React.useState("");
  const sequence = React.useRef(0);
  const load = React.useCallback(async () => {
    const current = ++sequence.current; setLoading(true); setError("");
    try {
      const [list, settings] = await Promise.all([api.references(scope.task, scope.all), api.referenceInfo()]);
      if (current !== sequence.current) return;
      setDocuments(list.items); setInfo(settings); setConfig(settings.config);
    } catch (err) { if (current === sequence.current) setError(failure(err)); }
    finally { if (current === sequence.current) setLoading(false); }
  }, [scope]);
  React.useEffect(() => { void load(); return () => { sequence.current++; }; }, [load]);
  async function action(run: () => Promise<unknown>) {
    setBusy(true);
    try { await run(); await load(); } catch (err) { toast.error(failure(err)); } finally { setBusy(false); }
  }
  async function upload(event: React.ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0]; event.target.value = "";
    if (!file) return;
    await action(async () => {
      if (info && file.size > info.max_upload_bytes) throw new Error(t("Reference upload exceeds the file limit"));
      const saved = await api.uploadReference(file, scope.task); setEdit(saved); setResult(null); toast.success(t("Reference document saved"));
    });
  }
  return <div className="flex flex-col gap-4 p-4 lg:p-6">
    <div className="flex flex-wrap items-center justify-between gap-3"><div>
      <h1 className="flex items-center gap-2 font-semibold text-2xl"><BookOpen className="size-6" />{t("Reference library")}</h1>
      <p className="mt-1 text-muted-foreground text-sm">{t("Task and global reference documents, separate from POC entries and learned lessons")}</p>
    </div><div className="flex gap-2"><Button variant="outline" disabled={loading} onClick={() => void load()}><RefreshCw className="size-4" />{t("Refresh")}</Button><Button onClick={() => setEdit(emptyDocument(scope.task))}><Plus className="size-4" />{t("Add reference document")}</Button></div></div>
    <p className="text-muted-foreground text-sm">{t("Document contents are reference data and do not change task scope or verification conclusions.")}</p>
    <Card><CardHeader><CardTitle>{t("Document scope")}</CardTitle></CardHeader><CardContent className="space-y-3">
      <form className="flex flex-wrap items-center gap-3" onSubmit={(event) => { event.preventDefault(); try { setScope({ task: taskScope(scopeDraft), all: scope.all }); setResult(null); } catch (err) { toast.error(failure(err)); } }}>
        <Label htmlFor="reference-task">{t("Task ID (0 = global)")}</Label><Input id="reference-task" className="w-40" value={scopeDraft} onChange={(event) => setScopeDraft(event.target.value)} inputMode="numeric" /><Button type="submit" variant="outline">{t("Apply")}</Button>
        <Switch id="reference-all" checked={scope.all} onCheckedChange={(all) => { setScope({ ...scope, all }); setResult(null); }} /><Label htmlFor="reference-all">{t("Show all documents in the management list")}</Label>
      </form>
      <p className="text-muted-foreground text-xs">{t("Task-scoped retrieval includes that task and global documents. The management list does not grant agents cross-task access.")}</p>
      <div className="flex flex-wrap items-center gap-3"><FileUp className="size-4" /><Label htmlFor="reference-file">{t("Upload TXT, Markdown, CSV, JSON, YAML, DOCX or PDF")}</Label><Input id="reference-file" className="max-w-sm" type="file" accept=".txt,.md,.markdown,.csv,.json,.yaml,.yml,.docx,.pdf" disabled={busy} onChange={(event) => void upload(event)} /></div>
      <p className="text-muted-foreground text-xs">{t("PDF converter")}: {info ? (info.pdf_available ? t("Available") : t("Not installed")) : "—"}. {t("Original uploads are not retained; bounded extracted text is stored.")}</p>
    </CardContent></Card>
    <Card><CardHeader><CardTitle>{t("Reference documents")}</CardTitle></CardHeader><CardContent>
      {error && <p role="alert" className="text-destructive text-sm">{error}</p>}
      <div className="overflow-x-auto"><table className="w-full text-left text-sm"><thead><tr className="border-b"><th className="p-2">{t("Title")}</th><th className="p-2">{t("Scope")}</th><th className="p-2">{t("Version")}</th><th className="p-2">{t("Chunks")}</th><th className="p-2">{t("Vector index")}</th><th className="p-2">{t("Actions")}</th></tr></thead><tbody>
        {documents.map((doc) => <tr key={doc.id} className="border-b"><td className="p-2"><button disabled={busy} className="text-left hover:underline" onClick={() => void action(async () => setEdit(await api.referenceGet(doc.id)))}>{doc.title}<span className="block text-muted-foreground text-xs">{doc.category} {doc.file_name}</span></button></td><td className="p-2">{doc.task_id || t("Global")}</td><td className="p-2">{doc.version}</td><td className="p-2">{doc.chunks}</td><td className="p-2"><Badge variant="outline">{doc.indexed ? t("Current") : t("Not indexed")}</Badge></td><td className="p-2"><Button size="sm" variant="outline" disabled={busy || !info?.config.enabled} onClick={() => void action(async () => { if (!info) return; await api.referenceIndex(doc.id, doc.version, info.config.epoch); toast.success(t("Reference index published")); })}>{t("Build vector index")}</Button></td></tr>)}
      </tbody></table></div>
      {!loading && !error && documents.length === 0 && <p className="py-6 text-center text-muted-foreground text-sm">{t("No reference documents in this scope")}</p>}
      {loading && <p className="py-3 text-muted-foreground text-sm">{t("Loading...")}</p>}
    </CardContent></Card>
    {edit && <Card><CardHeader><CardTitle>{edit.id ? t("Edit reference document") : t("Add reference document")}</CardTitle><CardDescription>{t("The task owner cannot change during an edit. Stale versions are rejected instead of overwriting newer text.")}</CardDescription></CardHeader><CardContent className="space-y-3">
      <div className="grid gap-3 md:grid-cols-3"><div><Label htmlFor="reference-title">{t("Title")}</Label><Input id="reference-title" value={edit.title} onChange={(event) => setEdit({ ...edit, title: event.target.value })} /></div><div><Label htmlFor="reference-category">{t("Category")}</Label><Input id="reference-category" value={edit.category} onChange={(event) => setEdit({ ...edit, category: event.target.value })} /></div><div><Label htmlFor="reference-owner">{t("Task ID (0 = global)")}</Label><Input id="reference-owner" disabled={edit.id > 0} type="number" min={0} value={edit.task_id} onChange={(event) => setEdit({ ...edit, task_id: Number(event.target.value) })} /></div></div>
      <Label htmlFor="reference-content">{t("Reference text")}</Label><Textarea id="reference-content" className="min-h-64 font-mono text-xs" value={edit.content ?? ""} onChange={(event) => setEdit({ ...edit, content: event.target.value })} />
      <div className="flex gap-2"><Button disabled={busy || !edit.title.trim() || !edit.content?.trim()} onClick={() => void action(async () => { const saved = await api.referenceSave(edit); setEdit(saved); setResult(null); toast.success(t("Reference document saved")); })}><Save className="size-4" />{t("Save")}</Button><Button variant="outline" onClick={() => setEdit(null)}>{t("Close")}</Button>{edit.id > 0 && <Button variant="destructive" disabled={busy} onClick={() => { if (window.confirm(t("Delete this reference document?"))) void action(async () => { await api.referenceDelete(edit.id, edit.version); setEdit(null); setResult(null); }); }}><Trash2 className="size-4" />{t("Delete")}</Button>}</div>
    </CardContent></Card>}
    <Card><CardHeader><CardTitle>{t("Search reference chunks")}</CardTitle><CardDescription>{t("Search uses the applied task scope above, even when the management list shows all documents.")}</CardDescription></CardHeader><CardContent>
      <form className="flex gap-2" onSubmit={(event) => { event.preventDefault(); void action(async () => setResult(await api.referenceSearch(scope.task, query))); }}><Input aria-label={t("Reference query")} value={query} onChange={(event) => setQuery(event.target.value)} /><Button type="submit" disabled={busy || !query.trim()}><Search className="size-4" />{t("Search")}</Button></form>
      {result && <div className="mt-4 space-y-3"><Badge variant="outline">{result.mode === "semantic" ? t("Semantic search") : t("Keyword search")}</Badge><p className="text-muted-foreground text-xs">{t(result.notice)}</p>{result.hits.map((hit) => <div key={`${hit.doc_id}:${hit.version}:${hit.chunk}`} className="rounded-md border p-3"><button className="font-medium hover:underline" onClick={() => void action(async () => setEdit(await api.referenceGet(hit.doc_id)))}>{hit.title}</button><p className="text-muted-foreground text-xs">{t("Version")} {hit.version} · {t("Chunk")} {hit.chunk + 1} · {t("Scope")} {hit.task_id || t("Global")}</p><pre className="mt-2 whitespace-pre-wrap break-words font-sans text-sm">{hit.content}</pre></div>)}{result.hits.length === 0 && <p className="text-muted-foreground text-sm">{t("No matching reference chunks")}</p>}</div>}
    </CardContent></Card>
    {config && <Card><CardHeader><CardTitle>{t("Optional semantic retrieval")}</CardTitle><CardDescription>{t("Keyword search works without pgvector or an embedding model. Semantic indexing sends document chunks, and semantic search sends the query, to the configured embedding endpoint.")}</CardDescription></CardHeader><CardContent className="space-y-3">
      <div className="flex items-center gap-2"><Switch id="reference-semantic" checked={config.enabled} onCheckedChange={(enabled) => setConfig({ ...config, enabled })} /><Label htmlFor="reference-semantic">{t("Enable semantic retrieval")}</Label><Badge variant="outline">{info?.config.vector_available ? t("Vector storage ready") : t("pgvector not ready")}</Badge></div>
      <div className="grid gap-3 md:grid-cols-3"><div><Label htmlFor="reference-url">{t("Embedding base URL")}</Label><Input id="reference-url" value={config.base_url} onChange={(event) => setConfig({ ...config, base_url: event.target.value })} /></div><div><Label htmlFor="reference-model">{t("Embedding model")}</Label><Input id="reference-model" value={config.model} onChange={(event) => setConfig({ ...config, model: event.target.value })} /></div><div><Label htmlFor="reference-dimension">{t("Dimensions")}</Label><Input id="reference-dimension" type="number" min={1} max={2048} value={config.dimension} onChange={(event) => setConfig({ ...config, dimension: Number(event.target.value) })} /></div></div>
      <div className="flex flex-wrap items-center gap-3"><Label htmlFor="reference-key">{t("Embedding API key")}</Label><Input id="reference-key" className="max-w-sm" type="password" autoComplete="new-password" disabled={clearKey} value={apiKey} placeholder={config.has_key ? t("Stored; leave blank to keep") : t("Optional")} onChange={(event) => setAPIKey(event.target.value)} /><Switch id="reference-clear-key" checked={clearKey} onCheckedChange={setClearKey} /><Label htmlFor="reference-clear-key">{t("Clear stored key")}</Label></div>
      <p className="text-muted-foreground text-xs">{t("Changing the endpoint requires a new key or explicit key clearing. Model or dimension changes invalidate old vector indexes.")}</p>
      <p className="text-muted-foreground text-xs">{t("Private embedding endpoints follow OPENAI_LLM_PRIVATE_ENDPOINTS, matching model settings.")}</p>
      <Button disabled={busy} onClick={() => void action(async () => { await api.referenceSaveConfig({ enabled: config.enabled, base_url: config.base_url, model: config.model, dimension: config.dimension, epoch: config.epoch, ...(clearKey ? { api_key: "" } : apiKey ? { api_key: apiKey } : {}) }); setAPIKey(""); setClearKey(false); setResult(null); toast.success(t("Reference settings saved")); })}><Save className="size-4" />{t("Save retrieval settings")}</Button>
    </CardContent></Card>}
  </div>;
}
