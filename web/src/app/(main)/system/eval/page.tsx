"use client";

import * as React from "react";
import { Sparkles } from "lucide-react";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { EvalClue, EvalRule, EvalSample } from "@/lib/types";
import { t } from "@/i18n";

export default function EvaluationLibraryPage() {
  const [samples, setSamples] = React.useState<EvalSample[]>([]);
  const [rules, setRules] = React.useState<EvalRule[]>([]);
  const [selected, setSelected] = React.useState<number | null>(null);
  const [clues, setClues] = React.useState<EvalClue[]>([]);
  const [loading, setLoading] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const [sample, setSample] = React.useState({ sha256: "", kind: "", size: "0", source_kind: "", source_ref: "", note: "" });
  const [clue, setClue] = React.useState({ clue_type: "", pattern: "", masked_value: "", evidence: "", confidence: "inferred" });

  const refresh = React.useCallback(async () => {
    setLoading(true);
    try {
      const [sampleRows, ruleRows] = await Promise.all([api.evalSamples(), api.evalRules()]);
      setSamples(sampleRows);
      setRules(ruleRows);
      if (selected === null && sampleRows.length > 0) setSelected(sampleRows[0].id);
      if (selected !== null) setClues(await api.evalClues(selected));
      setError("");
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally {
      setLoading(false);
    }
  }, [selected]);
  React.useEffect(() => { void refresh(); }, [refresh]);
  React.useEffect(() => {
    if (selected !== null) api.evalClues(selected).then(setClues).catch((reason) => setError((reason as Error).message));
  }, [selected]);

  async function addSample() {
    if (busy) return;
    setBusy(true);
    try {
      const result = await api.createEvalSample({ ...sample, size: Number(sample.size) });
      setSamples((current) => [result.sample, ...current.filter((row) => row.id !== result.sample.id)]);
      setSelected(result.sample.id);
      setSample({ sha256: "", kind: "", size: "0", source_kind: "", source_ref: "", note: "" });
      toast.success(t("Evaluation sample saved"));
    } catch (reason) {
      toast.error((reason as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function addClue() {
    if (selected === null || busy) return;
    setBusy(true);
    try {
      const result = await api.createEvalClue(selected, { ...clue, confidence: clue.confidence as "inferred" | "observed" });
      setClues((current) => [...current.filter((row) => row.id !== result.clue.id), result.clue]);
      setClue({ clue_type: "", pattern: "", masked_value: "", evidence: "", confidence: "inferred" });
      toast.success(t("Evaluation clue saved"));
    } catch (reason) {
      toast.error((reason as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function review(clueRow: EvalClue, verdict: "verified" | "rejected") {
    if (busy) return;
    setBusy(true);
    try {
      const result = await api.reviewEvalClue(clueRow.id, verdict);
      setClues((current) => current.map((row) => row.id === clueRow.id ? result.clue : row));
      setRules((current) => [...current.filter((row) => row.id !== result.rule.id), result.rule]);
      toast.success(t("Clue review saved"));
    } catch (reason) {
      toast.error((reason as Error).message);
    } finally {
      setBusy(false);
    }
  }

  async function promote(row: EvalSample, trust: "t0" | "t1" | "t2" | "quarantine") {
    if (busy) return;
    setBusy(true);
    try {
      const result = await api.setEvalSampleTrust(row.id, trust);
      setSamples((current) => current.map((sampleRow) => sampleRow.id === row.id ? result.sample : sampleRow));
 setRules(await api.evalRules());
      toast.success(t("Sample trust updated"));
    } catch (reason) {
      toast.error((reason as Error).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mx-auto flex w-full max-w-screen-2xl flex-col gap-4 p-4 lg:p-6">
      <div>
        <h1 className="text-lg font-semibold">{t("Evaluation sample library")}</h1>
        <p className="text-sm text-muted-foreground">{t("Only sample hashes, source references, normalized clues and masked values are stored. Sample bodies are not uploaded.")}</p>
      </div>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      <div className="grid gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader><CardTitle>{t("Register sample metadata")}</CardTitle><CardDescription>{t("Provide a SHA-256 obtained from the source. OpenAI records the reference and never uploads sample bytes.")}</CardDescription></CardHeader>
          <CardContent className="grid gap-3 sm:grid-cols-2">
            <EvalField label={t("SHA-256")} value={sample.sha256} onChange={(sha256) => setSample({ ...sample, sha256 })} />
            <EvalField label={t("Kind")} value={sample.kind} onChange={(kind) => setSample({ ...sample, kind })} />
            <EvalField label={t("Size in bytes")} value={sample.size} onChange={(size) => setSample({ ...sample, size })} />
            <EvalField label={t("Source kind")} value={sample.source_kind} onChange={(source_kind) => setSample({ ...sample, source_kind })} />
            <div className="grid gap-1 sm:col-span-2"><Label>{t("Source reference")}</Label><Input value={sample.source_ref} onChange={(event) => setSample({ ...sample, source_ref: event.target.value })} /></div>
            <div className="grid gap-1 sm:col-span-2"><Label>{t("Note")}</Label><Textarea value={sample.note} onChange={(event) => setSample({ ...sample, note: event.target.value })} /></div>
            <div className="sm:col-span-2"><Button disabled={busy} onClick={() => void addSample()}>{t("Save sample")}</Button></div>
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle className="flex items-center gap-2"><Sparkles className="size-4" />{t("Reusable rules")}</CardTitle><CardDescription>{t("Rules activate after at least five independently hashed samples, three source kinds, and 90% precision.")}</CardDescription></CardHeader>
          <CardContent className="space-y-2">
            <p className="text-sm">{t("{count} active rules", { count: rules.filter((row) => row.status === "active").length })}</p>
            {rules.slice(0, 12).map((row) => <div key={row.id} className="flex flex-wrap items-center gap-2 rounded border p-2 text-xs"><Badge variant={row.status === "active" ? "default" : "secondary"}>{row.status}</Badge><span className="font-medium">{row.clue_type}</span><span className="min-w-0 flex-1 truncate font-mono">{row.pattern}</span><span>{t("Support {count}", { count: row.support })}</span><span>{Math.round(row.precision * 100)}%</span></div>)}
          </CardContent>
        </Card>
      </div>
      <Card>
        <CardHeader><CardTitle>{t("Samples and trust tiers")}</CardTitle><CardDescription>{t("t0 is raw metadata, t1 is independently reviewed, t2 is supported by an active multi-source rule, quarantine is excluded.")}</CardDescription></CardHeader>
        <CardContent className="grid gap-3 lg:grid-cols-[minmax(220px,0.7fr)_minmax(0,1.3fr)]">
          <div className="max-h-[640px] space-y-2 overflow-auto">
            {loading && !samples.length ? <p className="text-sm text-muted-foreground">{t("Loading…")}</p> : samples.map((row) => <div key={row.id} className={`rounded border p-3 ${selected === row.id ? "border-primary bg-primary/5" : ""}`}>
              <button type="button" onClick={() => setSelected(row.id)} className="w-full text-left"><div className="flex items-center justify-between gap-2"><span className="font-medium">{row.kind}</span><Badge variant="secondary">{row.trust}</Badge></div><p className="mt-1 truncate font-mono text-xs">{row.sha256}</p><p className="mt-1 text-xs text-muted-foreground">{row.source_kind} · {row.size} B</p></button>
              <div className="mt-2 flex flex-wrap gap-1">{row.trust === "t0" && <Button size="xs" variant="outline" disabled={busy} onClick={() => void promote(row, "t1")}>{t("Promote to t1")}</Button>}{row.trust === "t1" && <Button size="xs" variant="outline" disabled={busy} onClick={() => void promote(row, "t2")}>{t("Promote to t2")}</Button>}{row.trust === "quarantine" && <Button size="xs" variant="outline" disabled={busy} onClick={() => void promote(row,"t0")}>{t("Release to t0")}</Button>}{row.trust !== "quarantine" && <Button size="xs" variant="ghost" disabled={busy} onClick={() => void promote(row, "quarantine")}>{t("Quarantine")}</Button>}</div>
            </div>)}
          </div>
          <div className="space-y-3">
            {selected === null ? <p className="text-sm text-muted-foreground">{t("Select a sample to review its clues")}</p> : <>
              <div className="grid gap-2 rounded border p-3 sm:grid-cols-2">
                <EvalField label={t("Clue type")} value={clue.clue_type} onChange={(clue_type) => setClue({ ...clue, clue_type })} />
                <EvalField label={t("Normalized pattern")} value={clue.pattern} onChange={(pattern) => setClue({ ...clue, pattern })} />
                <EvalField label={t("Masked value")} value={clue.masked_value} onChange={(masked_value) => setClue({ ...clue, masked_value })} />
                <div className="grid gap-1"><Label>{t("Confidence")}</Label><NativeSelect value={clue.confidence} onChange={(event) => setClue({ ...clue, confidence: event.target.value })}><NativeSelectOption value="inferred">{t("Inferred")}</NativeSelectOption><NativeSelectOption value="observed">{t("Observed")}</NativeSelectOption></NativeSelect></div>
                <div className="grid gap-1 sm:col-span-2"><Label>{t("Clue evidence")}</Label><Textarea value={clue.evidence} onChange={(event) => setClue({ ...clue, evidence: event.target.value })} /></div>
                <Button size="sm" disabled={busy} onClick={() => void addClue()}>{t("Add clue")}</Button>
              </div>
              {clues.map((row) => <div key={row.id} className="flex flex-wrap items-center gap-2 rounded border p-3"><Badge variant={row.verdict === "verified" ? "default" : "secondary"}>{row.verdict}</Badge><span className="font-medium">{row.clue_type}</span><code className="min-w-0 flex-1 break-all text-xs">{row.pattern}</code>{row.masked_value && <span className="font-mono text-xs">{row.masked_value}</span>}{row.verdict === "pending" && <><Button size="xs" disabled={busy} onClick={() => void review(row, "verified")}>{t("Verify")}</Button><Button size="xs" variant="outline" disabled={busy} onClick={() => void review(row, "rejected")}>{t("Reject")}</Button></>}</div>)}
            </>}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

function EvalField({ label, value, onChange }: { label: string; value: string; onChange: (value: string) => void }) {
  return <div className="grid gap-1"><Label>{label}</Label><Input value={value} onChange={(event) => onChange(event.target.value)} /></div>;
}
