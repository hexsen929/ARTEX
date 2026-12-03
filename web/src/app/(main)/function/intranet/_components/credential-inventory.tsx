"use client";

import * as React from "react";
import { Loader2Icon, RefreshCwIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { credentialInventoryAPI, type InventoryCredential, type InventoryCredentialKind, type InventoryCredentialPage, type InventoryCredentialPatch, type InventorySuggestionPlan } from "@/lib/credential-inventory-api";
import type { IntranetScope } from "@/lib/intranet-api";

const kinds: InventoryCredentialKind[] = ["password", "hash", "token", "api_key", "certificate", "ssh_key", "other"];
const emptyForm = { kind: "password" as InventoryCredentialKind, domain: "", username: "", secret: "", note: "", asset: "", intent: "", session: "", clearUsername: false, clearNote: false };
const emptyPage: InventoryCredentialPage = { items: [], total: 0, limit: 25, offset: 0 };

// This component keeps sensitive input only in the mounted form, clears it
// after save/scope changes, and receives metadata-only server projections.
export function CredentialInventory({ scope }: { scope: IntranetScope }) {
  const scopeKey = `${scope.taskId}:${scope.companyId ?? ""}`;
  const [result, setResult] = React.useState({ key: "", page: emptyPage });
  const [offset, setOffset] = React.useState(0);
  const [revision, refresh] = React.useReducer((value: number) => value + 1, 0);
  const [loading, setLoading] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [editor, setEditor] = React.useState<number | "new" | null>(null);
  const [form, setForm] = React.useState(emptyForm);
  const [targetDomain, setTargetDomain] = React.useState("");
  const [targetAsset, setTargetAsset] = React.useState("");
  const [plan, setPlan] = React.useState<InventorySuggestionPlan | null>(null);
  const lifetime = React.useRef<AbortController | null>(null);
  const page = result.key === scopeKey ? result.page : emptyPage;

  React.useEffect(() => {
    const controller = new AbortController();
    lifetime.current = controller;
    setOffset(0); setEditor(null); setForm(emptyForm); setPlan(null); setTargetDomain(""); setTargetAsset(""); setError(""); setBusy(false);
    return () => { controller.abort(); lifetime.current = null; };
  }, [scopeKey]);

  React.useEffect(() => {
    const controller = new AbortController();
    setLoading(true); setError("");
    void credentialInventoryAPI.list({ taskId: scope.taskId, companyId: scope.companyId }, offset, controller.signal)
      .then((value) => { if (!controller.signal.aborted) setResult({ key: scopeKey, page: value }); })
      .catch((reason) => { if (!controller.signal.aborted) setError(reason instanceof Error ? reason.message : String(reason)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [scope.taskId, scope.companyId, scopeKey, offset, revision]);

  React.useEffect(() => {
    if (loading || result.key !== scopeKey) return;
    const lastOffset = Math.max(0, Math.floor((page.total - 1) / 25) * 25);
    if (offset > lastOffset) setOffset(lastOffset);
  }, [loading, result.key, scopeKey, page.total, offset]);

  async function action(run: (signal: AbortSignal) => Promise<unknown>, closeEditor = false) {
    const signal = lifetime.current?.signal;
    if (busy || !signal || signal.aborted) return;
    setBusy(true); setError("");
    try {
      await run(signal);
      if (!signal.aborted) {
        if (closeEditor) { setEditor(null); setForm(emptyForm); }
        setPlan(null); refresh();
      }
    } catch (reason) {
      if (!signal.aborted) setError(reason instanceof Error ? reason.message : String(reason));
    } finally { if (!signal.aborted) setBusy(false); }
  }
  function startEdit(item?: InventoryCredential) {
    setEditor(item?.id ?? "new");
    setForm(item ? { ...emptyForm, kind: item.kind, domain: item.domain } : emptyForm);
    setError("");
  }
  function id(value: string): number {
    const parsed = value === "" ? 0 : Number(value);
    if (!Number.isSafeInteger(parsed) || parsed < 0 || (value !== "" && parsed === 0)) throw new Error(t("Source IDs must be positive whole numbers."));
    return parsed;
  }
  async function save(event: React.FormEvent) {
    event.preventDefault();
    if (editor === "new") {
      await action((signal) => credentialInventoryAPI.create(scope, {
        kind: form.kind, domain: form.domain, username: form.username, secret: form.secret, note: form.note, source: "manual",
        source_host_asset_id: id(form.asset), source_intent_id: id(form.intent), source_session_id: id(form.session),
      }, signal), true);
    } else if (editor !== null) {
      const patch: InventoryCredentialPatch = { kind: form.kind, domain: form.domain };
      if (form.username || form.clearUsername) patch.username = form.username;
      if (form.secret) patch.secret = form.secret;
      if (form.note || form.clearNote) patch.note = form.note;
      await action((signal) => credentialInventoryAPI.update(scope, editor, patch, signal), true);
    }
  }
  async function suggest(event: React.FormEvent) {
    event.preventDefault();
    const signal = lifetime.current?.signal;
    if (busy || !signal || signal.aborted) return;
    setBusy(true); setError(""); setPlan(null);
    try {
      const value = await credentialInventoryAPI.plan(scope, { domain: targetDomain, asset_id: id(targetAsset) }, signal);
      if (!signal.aborted) setPlan(value);
    } catch (reason) { if (!signal.aborted) setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { if (!signal.aborted) setBusy(false); }
  }
  const reasons: Record<string, string> = {
    exact_explicit_domain: t("Exact recorded domain match"),
    exact_explicit_source_asset: t("Exact recorded source asset match"),
    operator_marked_verified: t("Marked verified by an operator"),
  };

  return <Card data-testid="credential-inventory">
    <CardHeader><div className="flex flex-wrap items-center justify-between gap-3"><CardTitle>{t("Credential inventory")}</CardTitle><div className="flex gap-2"><Button variant="outline" size="sm" disabled={busy} onClick={() => refresh()}><RefreshCwIcon />{t("Refresh")}</Button><Button size="sm" disabled={busy} onClick={() => startEdit()}>{t("Add inventory entry")}</Button></div></div><CardDescription>{t("Evidence credentials are separate from task test accounts. Lists show masked metadata only.")}</CardDescription></CardHeader>
    <CardContent className="space-y-5">
      {error && <p role="alert" className="break-all text-destructive text-sm">{error}</p>}
      {loading && <p role="status" className="flex gap-2 text-muted-foreground text-sm"><Loader2Icon className="size-4 animate-spin" />{t("Loading")}</p>}
      {editor !== null && <form onSubmit={(event) => void save(event)} className="space-y-3 rounded-md border p-4" data-testid="credential-inventory-editor">
        <p className="text-sm font-medium">{editor === "new" ? t("Add inventory entry") : t("Edit inventory entry #{id}", { id: editor })}</p>
        <p className="text-muted-foreground text-xs">{t("Sensitive inputs clear after saving and are never returned. Leave replacement fields empty to keep existing values.")}</p>
        <div className="grid gap-3 md:grid-cols-2">
          <div className="space-y-1"><Label htmlFor="inventory-kind">{t("Type")}</Label><select id="inventory-kind" value={form.kind} onChange={(event) => setForm({ ...form, kind: event.target.value as InventoryCredentialKind })} className="h-9 w-full rounded-md border bg-background px-3 text-sm" disabled={busy}>{kinds.map((kind) => <option key={kind} value={kind}>{kind}</option>)}</select></div>
          <div className="space-y-1"><Label htmlFor="inventory-domain">{t("Domain")}</Label><Input id="inventory-domain" value={form.domain} maxLength={253} onChange={(event) => setForm({ ...form, domain: event.target.value })} autoComplete="off" disabled={busy} /></div>
          <div className="space-y-1"><Label htmlFor="inventory-username">{t("Username")}</Label><Input id="inventory-username" value={form.username} maxLength={1024} onChange={(event) => setForm({ ...form, username: event.target.value })} autoComplete="off" disabled={busy || form.clearUsername} />{editor !== "new" && <label className="flex items-center gap-2 text-xs"><input type="checkbox" checked={form.clearUsername} onChange={(event) => setForm({ ...form, clearUsername: event.target.checked, username: "" })} disabled={busy} />{t("Clear stored username")}</label>}</div>
          {editor === "new" && <div className="space-y-1"><Label htmlFor="inventory-source-asset">{t("Source asset ID")}</Label><Input id="inventory-source-asset" type="number" min={1} step={1} value={form.asset} onChange={(event) => setForm({ ...form, asset: event.target.value })} disabled={busy} /></div>}
          {editor === "new" && <><div className="space-y-1"><Label htmlFor="inventory-source-intent">{t("Source intent ID")}</Label><Input id="inventory-source-intent" type="number" min={1} step={1} value={form.intent} onChange={(event) => setForm({ ...form, intent: event.target.value })} disabled={busy} /></div><div className="space-y-1"><Label htmlFor="inventory-source-session">{t("Source session ID")}</Label><Input id="inventory-source-session" type="number" min={1} step={1} value={form.session} onChange={(event) => setForm({ ...form, session: event.target.value })} disabled={busy} /></div></>}
        </div>
        <div className="space-y-1"><Label htmlFor="inventory-secret">{t("Secret value")}</Label><Textarea id="inventory-secret" value={form.secret} maxLength={131072} onChange={(event) => setForm({ ...form, secret: event.target.value })} required={editor === "new"} autoComplete="off" spellCheck={false} disabled={busy} className="font-mono text-xs" /></div>
        <div className="space-y-1"><Label htmlFor="inventory-note">{t("Encrypted note")}</Label><Textarea id="inventory-note" value={form.note} maxLength={16384} onChange={(event) => setForm({ ...form, note: event.target.value })} autoComplete="off" disabled={busy || form.clearNote} />{editor !== "new" && <label className="flex items-center gap-2 text-xs"><input type="checkbox" checked={form.clearNote} onChange={(event) => setForm({ ...form, clearNote: event.target.checked, note: "" })} disabled={busy} />{t("Clear stored note")}</label>}</div>
        <div className="flex gap-2"><Button type="submit" disabled={busy}>{t("Save")}</Button><Button type="button" variant="outline" disabled={busy} onClick={() => { setEditor(null); setForm(emptyForm); }}>{t("Cancel")}</Button></div>
      </form>}
      {!loading && !page.items.length ? <p className="rounded-md border border-dashed p-4 text-muted-foreground text-sm">{t("No evidence credentials recorded for this task.")}</p> : <div className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>ID</TableHead><TableHead>{t("Type")}</TableHead><TableHead>{t("Domain")}</TableHead><TableHead>{t("Username")}</TableHead><TableHead>{t("Source lineage")}</TableHead><TableHead>{t("Verification")}</TableHead><TableHead>{t("Actions")}</TableHead></TableRow></TableHeader><TableBody>{page.items.map((item) => <TableRow key={item.id} data-testid="credential-inventory-row"><TableCell>#{item.id}</TableCell><TableCell>{item.kind}</TableCell><TableCell className="max-w-52 break-all">{item.domain || "—"}</TableCell><TableCell className="font-mono">{item.username_masked || "—"}</TableCell><TableCell className="whitespace-normal text-xs"><p>{t("Task")} #{item.source_task_id} · {item.source}</p>{item.source_host_asset_id && <p>{t("Asset")} #{item.source_host_asset_id}</p>}{item.source_intent_id && <p>{t("Intent")} #{item.source_intent_id}</p>}{item.source_session_id && <p>{t("Session")} #{item.source_session_id}</p>}</TableCell><TableCell><Badge variant={item.verified ? "secondary" : "outline"}>{item.verified ? t("Verified") : t("Unverified")}</Badge></TableCell><TableCell><div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" disabled={busy} onClick={() => startEdit(item)}>{t("Edit")}</Button><Button size="sm" variant="outline" disabled={busy} onClick={() => void action((signal) => credentialInventoryAPI.verify(scope, item.id, !item.verified, signal))}>{item.verified ? t("Mark unverified") : t("Mark verified")}</Button><Button size="sm" variant="ghost" disabled={busy} onClick={() => { if (window.confirm(t("Delete inventory entry #{id}?", { id: item.id }))) void action((signal) => credentialInventoryAPI.remove(scope, item.id, signal)); }}>{t("Delete")}</Button></div></TableCell></TableRow>)}</TableBody></Table></div>}
      <div className="flex flex-wrap items-center justify-between gap-3 text-sm"><span>{t("{count} inventory entries", { count: page.total })}</span><div className="flex gap-2"><Button size="sm" variant="outline" disabled={loading || busy || offset === 0} onClick={() => setOffset(Math.max(0, offset - 25))}>{t("Previous")}</Button><Button size="sm" variant="outline" disabled={loading || busy || offset + page.limit >= page.total} onClick={() => setOffset(offset + 25)}>{t("Next")}</Button></div></div>
      <form onSubmit={(event) => void suggest(event)} className="space-y-3 rounded-md border p-4" data-testid="credential-inventory-plan"><p className="text-sm font-medium">{t("Review matching evidence")}</p><p className="text-muted-foreground text-xs">{t("Suggestions use exact recorded matches only. No connection or sign-in is attempted.")}</p><div className="grid gap-3 md:grid-cols-2"><div className="space-y-1"><Label htmlFor="inventory-target-domain">{t("Explicit target domain")}</Label><Input id="inventory-target-domain" value={targetDomain} onChange={(event) => { setTargetDomain(event.target.value); setPlan(null); }} maxLength={253} disabled={busy} /></div><div className="space-y-1"><Label htmlFor="inventory-target-asset">{t("Explicit target asset ID")}</Label><Input id="inventory-target-asset" type="number" min={1} step={1} value={targetAsset} onChange={(event) => { setTargetAsset(event.target.value); setPlan(null); }} disabled={busy} /></div></div><Button type="submit" size="sm" variant="outline" disabled={busy || (!targetDomain.trim() && !targetAsset)}>{t("Build review suggestions")}</Button>{plan && <div className="space-y-2 text-sm">{!plan.items.length && <p>{t("No exact recorded matches found.")}</p>}{plan.items.map((item) => <p key={item.credential_id}>#{item.credential_id} · {item.score}/100 · {item.reasons.map((reason) => reasons[reason] ?? reason).join(" · ")}</p>)}{plan.truncated && <p className="text-muted-foreground">{t("Only the first 500 matching records are included.")}</p>}</div>}</form>
    </CardContent>
  </Card>;
}
