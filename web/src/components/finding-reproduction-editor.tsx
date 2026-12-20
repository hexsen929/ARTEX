"use client";

import * as React from "react";
import { t } from "@/i18n";
import { reportAPI } from "@/lib/report-api";
import type { Finding } from "@/lib/types";
import type { ReproductionStep, StructuredReproduction } from "@/lib/report-types";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";

const step = (): ReproductionStep => ({
  title: "",
  request: "",
  response: "",
  expected: "",
  proves: "",
  traffic_ids: [],
});
const empty = (): StructuredReproduction => ({ entry_point: "", prerequisites: [], steps: [step()], provenance: "" });
const fields = [
  ["title", "Observed action"],
  ["request", "Request or command"],
  ["response", "Response or output"],
  ["expected", "Expected observation"],
  ["proves", "Proof and limitations"],
  ["traffic_ids", "Bound traffic IDs (comma separated)"],
] as const;

export function FindingReproductionEditor({
  finding,
  contextTask,
  onSaved,
}: {
  finding: Finding;
  contextTask?: string;
  onSaved: (finding: Finding) => void;
}) {
  const [draft, setDraft] = React.useState<StructuredReproduction>(() =>
    structuredClone(finding.reproduction ?? empty()),
  );
  const [editing, setEditing] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const previousVersion = React.useRef(finding.evidence_version);
  React.useEffect(() => {
    if (previousVersion.current !== finding.evidence_version) {
      previousVersion.current = finding.evidence_version;
      if (editing) setError(t("Evidence changed while editing. Reload the saved steps before saving again."));
      else setDraft(structuredClone(finding.reproduction ?? empty()));
    }
  }, [finding.evidence_version, finding.reproduction, editing]);
  const editVersion = React.useRef(finding.evidence_version);
  async function save() {
    setBusy(true);
    setError("");
    try {
      const saved = await reportAPI.saveReproduction(
        { ...finding, evidence_version: editVersion.current },
        draft,
        contextTask,
      );
      setEditing(false);
      setDraft(structuredClone(saved.reproduction ?? empty()));
      onSaved(saved);
    } catch (err) {
      setError(err instanceof Error ? t(err.message) : t("Failed to save reproduction"));
    } finally {
      setBusy(false);
    }
  }
  function update(index: number, key: keyof ReproductionStep, value: string) {
    setDraft((d) => ({
      ...d,
      steps: d.steps.map((s, i) =>
        i === index
          ? {
              ...s,
              [key]:
                key === "traffic_ids"
                  ? value
                      .split(",")
                      .map((v) => v.trim())
                      .filter(Boolean)
                  : value,
            }
          : s,
      ),
    }));
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("Structured reproduction")}</CardTitle>
        <CardDescription>
          {t(
            "Record observed actions and existing evidence. Saving steps does not verify the finding or run commands.",
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {error && (
          <p role="alert" className="text-destructive text-sm">
            {error}
          </p>
        )}
        {!editing ? (
          <>
            {finding.reproduction ? (
              <>
                <p className="break-words text-sm">{finding.reproduction.entry_point}</p>
                {finding.reproduction.shortest_path?.length ? (
                  <div className="space-y-2 rounded-md border border-primary/25 bg-primary/5 p-3">
                    <p className="font-medium text-sm">{t("Shortest reproducible chain")}</p>
                    {finding.reproduction.shortest_path.map((s, i) => (
                      <div key={i} className="space-y-1">
                        <p className="font-medium text-sm">{i + 1}. {s.title}</p>
                        <p className="text-muted-foreground text-xs">{t("Request or command")}</p>
                        <pre className="whitespace-pre-wrap break-words text-sm">{s.request}</pre>
                        <p className="text-muted-foreground text-xs">{t("Expected observation")}</p>
                        <pre className="whitespace-pre-wrap break-words text-sm">{s.expected}</pre>
                      </div>
                    ))}
                    {finding.reproduction.actual_chain_difference && (
                      <p className="text-muted-foreground text-sm">
                        {t("Observed chain difference")}: {finding.reproduction.actual_chain_difference}
                      </p>
                    )}
                  </div>
                ) : null}
                {finding.reproduction.prerequisites?.map((value, i) => (
                  <p key={i} className="text-muted-foreground text-sm">
                    {value}
                  </p>
                ))}
                {finding.reproduction.steps.map((s, i) => (
                  <div key={i} className="space-y-2 rounded-md border p-3">
                    <p className="font-medium">
                      {i + 1}. {s.title}
                    </p>
                    {fields
                      .filter(([key]) => key !== "title")
                      .map(([key, label]) => {
                        const value = key === "traffic_ids" ? s.traffic_ids?.join(", ") : s[key];
                        return value ? (
                          <div key={key}>
                            <p className="text-muted-foreground text-xs">{t(label)}</p>
                            <pre className="whitespace-pre-wrap break-words text-sm">{value}</pre>
                          </div>
                        ) : null;
                      })}
                  </div>
                ))}
                <p className="text-muted-foreground text-sm">{finding.reproduction.provenance}</p>
              </>
            ) : (
              <p className="text-muted-foreground text-sm">{t("No structured reproduction saved")}</p>
            )}
            {!finding.inherited && (
              <Button
                variant="outline"
                onClick={() => {
                  editVersion.current = finding.evidence_version;
                  setDraft(structuredClone(finding.reproduction ?? empty()));
                  setError("");
                  setEditing(true);
                }}
              >
                {t("Edit saved steps")}
              </Button>
            )}
          </>
        ) : (
          <fieldset disabled={busy} className="space-y-3">
            <Label htmlFor="repro-entry">{t("Entry point")}</Label>
            <Input
              id="repro-entry"
              maxLength={2000}
              value={draft.entry_point}
              onChange={(e) => setDraft({ ...draft, entry_point: e.target.value })}
            />
            <Label htmlFor="repro-preconditions">{t("Prerequisites (one per line)")}</Label>
            <Textarea
              id="repro-preconditions"
              value={draft.prerequisites.join("\n")}
              onChange={(e) => setDraft({ ...draft, prerequisites: e.target.value.split("\n").filter(Boolean) })}
            />
            {draft.steps.map((s, i) => (
              <div key={i} className="space-y-2 rounded-md border p-3">
                <p className="font-medium">{t("Step {number}", { number: i + 1 })}</p>
                {fields.map(([key, label]) => (
                  <div key={key}>
                    <Label htmlFor={`repro-${i}-${key}`}>{t(label)}</Label>
                    <Textarea
                      id={`repro-${i}-${key}`}
                      value={key === "traffic_ids" ? (s.traffic_ids?.join(", ") ?? "") : s[key]}
                      onChange={(e) => update(i, key, e.target.value)}
                    />
                  </div>
                ))}
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={draft.steps.length <= 1}
                  onClick={() => setDraft({ ...draft, steps: draft.steps.filter((_, n) => n !== i) })}
                >
                  {t("Remove step")}
                </Button>
              </div>
            ))}
            <Button
              variant="outline"
              disabled={draft.steps.length >= 32}
              onClick={() => setDraft({ ...draft, steps: [...draft.steps, step()] })}
            >
              {t("Add step")}
            </Button>
            <Label htmlFor="repro-source">{t("Observation source")}</Label>
            <Textarea
              id="repro-source"
              maxLength={4000}
              value={draft.provenance}
              onChange={(e) => setDraft({ ...draft, provenance: e.target.value })}
            />
            <div className="flex flex-wrap gap-2">
              <Button disabled={draft.steps.some((s) => !s.title.trim())} onClick={() => void save()}>
                {t("Save")}
              </Button>
              <Button
                variant="outline"
                onClick={() => {
                  setEditing(false);
                  setError("");
                }}
              >
                {t("Cancel")}
              </Button>
              <Button
                variant="ghost"
                onClick={() => {
                  editVersion.current = finding.evidence_version;
                  setDraft(structuredClone(finding.reproduction ?? empty()));
                  setError("");
                }}
              >
                {t("Reload saved steps")}
              </Button>
            </div>
          </fieldset>
        )}
      </CardContent>
    </Card>
  );
}
