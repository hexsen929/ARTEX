"use client";

import * as React from "react";
import { Loader2Icon, PlayIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { intranetAPI, type IntranetScope, type ShellSession } from "@/lib/intranet-api";

type Entry = { command: string; stdout?: string; stderr?: string; error?: string };
function encodeText(text: string): string {
  let binary = "";
  for (const value of new TextEncoder().encode(text)) binary += String.fromCharCode(value);
  return btoa(binary);
}

// Each workbench is keyed by task and session. Abort old requests on close or
// scope switch; late replies can never populate the next session's terminal.
export function SessionWorkbench({ scope, session, onClose }: { scope: IntranetScope; session: ShellSession; onClose: () => void }) {
  const [tab, setTab] = React.useState("command");
  const [command, setCommand] = React.useState("");
  const [timeout, setTimeoutValue] = React.useState("30");
  const [history, setHistory] = React.useState<Entry[]>([]);
  const [path, setPath] = React.useState("");
  const [content, setContent] = React.useState("");
  const [loadedPath, setLoadedPath] = React.useState("");
  const [writeReady, setWriteReady] = React.useState(false);
  const [truncated, setTruncated] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [notice, setNotice] = React.useState("");
  const lifetime = React.useRef<AbortController | null>(null);
  React.useEffect(() => {
    const controller = new AbortController();
    lifetime.current = controller;
    return () => { controller.abort(); lifetime.current = null; };
  }, []);

  async function run() {
    const entered = command.trim();
    const signal = lifetime.current?.signal;
    if (!entered || busy || !signal || signal.aborted) return;
    setBusy(true); setError("");
    try {
      const result = await intranetAPI.exec(scope, session.id, entered, Number(timeout), signal);
      if (!signal.aborted) { setHistory((items) => [...items, { command: entered, ...result }]); setCommand(""); }
    } catch (reason) {
      if (!signal.aborted) setHistory((items) => [...items, { command: entered, error: reason instanceof Error ? reason.message : String(reason) }]);
    } finally { if (!signal.aborted) setBusy(false); }
  }
  async function read() {
    const target = path.trim();
    const signal = lifetime.current?.signal;
    if (!target || busy || !signal || signal.aborted) return;
    setWriteReady(false);
    setBusy(true); setError(""); setNotice("");
    try {
      const result = await intranetAPI.read(scope, session.id, target, signal);
      if (!signal.aborted) { setContent(result.content); setLoadedPath(target); setTruncated(result.truncated); setWriteReady(true); }
    } catch (reason) { if (!signal.aborted) setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { if (!signal.aborted) setBusy(false); }
  }
  async function write() {
    const target = path.trim();
    const signal = lifetime.current?.signal;
    if (!target || busy || !signal || signal.aborted || truncated || !writeReady || loadedPath !== target) return;
    if (!window.confirm(t("Write this content to {path}?", { path: target }))) return;
    setBusy(true); setError(""); setNotice("");
    try {
      const result = await intranetAPI.write(scope, session.id, target, encodeText(content), signal);
      if (!signal.aborted) setNotice(t("Wrote {bytes} bytes", { bytes: result.bytes }));
    } catch (reason) { if (!signal.aborted) setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { if (!signal.aborted) setBusy(false); }
  }

  return (
    <Sheet open onOpenChange={(open) => { if (!open) onClose(); }}>
      <SheetContent className="gap-0 p-0 data-[side=right]:w-full data-[side=right]:sm:max-w-3xl" data-testid="intranet-session-workbench">
        <SheetHeader className="border-b p-4 pr-12">
          <SheetTitle>{t("Shell session #{id}", { id: session.id })}</SheetTitle>
          <SheetDescription className="break-all">{session.url} · {session.kind} · {t("Task")} #{scope.taskId}</SheetDescription>
        </SheetHeader>
        <Tabs value={tab} onValueChange={setTab} className="min-h-0 flex-1 gap-0">
          <TabsList className="m-3"><TabsTrigger value="command">{t("Command terminal")}</TabsTrigger><TabsTrigger value="files">{t("Read and write files")}</TabsTrigger></TabsList>
          <TabsContent value="command" className="flex min-h-0 flex-1 flex-col px-3 pb-3">
            <div className="min-h-48 flex-1 overflow-auto rounded-md bg-neutral-950 p-3 font-mono text-xs" aria-live="polite" data-testid="intranet-terminal-output">
              {!history.length && <p className="text-neutral-400">{t("Commands run only after you press Execute.")}</p>}
              {history.map((entry, index) => <div key={`${index}-${entry.command}`} className="mb-4 last:mb-0">
                <div className="whitespace-pre-wrap break-all text-emerald-400">$ {entry.command}</div>
                {entry.stdout && <pre className="whitespace-pre-wrap break-all text-neutral-100">{entry.stdout}</pre>}
                {(entry.stderr || entry.error) && <pre className="whitespace-pre-wrap break-all text-red-400">{entry.stderr}{entry.error}</pre>}
                {!entry.stdout && !entry.stderr && !entry.error && <span className="text-neutral-500">{t("No output")}</span>}
              </div>)}
            </div>
            <form className="mt-3 flex flex-wrap items-end gap-2" onSubmit={(event) => { event.preventDefault(); void run(); }}>
              <div className="min-w-0 flex-1 space-y-1"><Label htmlFor="intranet-command">{t("Command")}</Label><Input id="intranet-command" data-testid="intranet-command" value={command} onChange={(event) => setCommand(event.target.value)} disabled={busy} autoComplete="off" className="font-mono" /></div>
              <Select value={timeout} onValueChange={setTimeoutValue} disabled={busy}><SelectTrigger className="w-24" aria-label={t("Command timeout")}><SelectValue /></SelectTrigger><SelectContent>{[10, 30, 60, 120].map((seconds) => <SelectItem value={String(seconds)} key={seconds}>{seconds}s</SelectItem>)}</SelectContent></Select>
              <Button type="submit" disabled={busy || !command.trim()}>{busy ? <Loader2Icon className="animate-spin" /> : <PlayIcon />}{t("Execute")}</Button>
            </form>
          </TabsContent>
          <TabsContent value="files" className="min-h-0 space-y-3 overflow-auto px-3 pb-3">
            <div className="space-y-1"><Label htmlFor="intranet-file-path">{t("File path")}</Label><div className="flex gap-2"><Input id="intranet-file-path" value={path} onChange={(event) => { setPath(event.target.value); setNotice(""); }} disabled={busy} className="min-w-0 font-mono" autoComplete="off" /><Button variant="outline" onClick={() => void read()} disabled={busy || !path.trim()}>{t("Read file")}</Button></div></div>
            <div className="space-y-1"><Label htmlFor="intranet-file-content">{t("File content")}</Label><Textarea id="intranet-file-content" value={content} onChange={(event) => setContent(event.target.value)} disabled={busy || !loadedPath || loadedPath !== path.trim() || truncated} rows={16} className="font-mono" /></div>
            <p className="text-muted-foreground text-xs">{t("Read a file before editing it. Changing the path requires another read.")}</p>
            {truncated && <p role="status" className="text-amber-600 text-sm">{t("The file was truncated for display. Writing is disabled to avoid replacing it with partial content.")}</p>}
            <Button onClick={() => void write()} disabled={busy || !writeReady || !loadedPath || loadedPath !== path.trim() || truncated}>{t("Write file")}</Button>
            {error && <p role="alert" className="text-destructive text-sm">{error}</p>}
            {notice && <p role="status" className="text-sm">{notice}</p>}
          </TabsContent>
        </Tabs>
      </SheetContent>
    </Sheet>
  );
}
