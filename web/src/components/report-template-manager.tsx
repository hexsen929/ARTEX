"use client";

import * as React from "react";
import { toast } from "sonner";
import { t } from "@/i18n";
import { reportAPI } from "@/lib/report-api";
import type { ReportTemplate } from "@/lib/report-types";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";

const empty = (): ReportTemplate => ({
  id: 0,
  version: 0,
  name: "",
  title: "",
  company: "",
  client: "",
  project: "",
  personnel: "",
  locale: "en",
  footer: "",
  logo: "",
});
const fields = [
  ["name", "Template name"],
  ["title", "Report title"],
  ["company", "Prepared by"],
  ["client", "Client"],
  ["project", "Project"],
  ["personnel", "Personnel"],
  ["footer", "Footer text"],
] as const;

export function ReportTemplateManager() {
  const [items, setItems] = React.useState<ReportTemplate[]>([]);
  const [draft, setDraft] = React.useState<ReportTemplate>(empty);
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  const load = React.useCallback(async () => {
    try {
      setItems(await reportAPI.templates());
      setError("");
    } catch (err) {
      setError(err instanceof Error ? t(err.message) : t("Failed to load report templates"));
    }
  }, []);
  React.useEffect(() => {
    void load();
  }, [load]);
  async function action(run: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await run();
      await load();
    } catch (err) {
      setError(err instanceof Error ? t(err.message) : t("Report template operation failed"));
    } finally {
      setBusy(false);
    }
  }
  async function logo(file?: File) {
    if (!file) return;
    if (file.size > 256 * 1024 || !["image/png", "image/jpeg"].includes(file.type)) {
      setError(t("Logo must be a PNG or JPEG no larger than 256 KiB"));
      return;
    }
    const bytes = new Uint8Array(await file.arrayBuffer());
    let binary = "";
    for (const byte of bytes) binary += String.fromCharCode(byte);
    setDraft((row) => ({ ...row, logo: btoa(binary) }));
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("Word report templates")}</CardTitle>
        <CardDescription>
          {t("Save display metadata and a logo for Word exports. Template changes use version checks.")}
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-4">
        {error && (
          <p role="alert" className="text-destructive text-sm">
            {error}
          </p>
        )}
        <div className="flex flex-wrap gap-2">
          <Button disabled={busy} variant="outline" onClick={() => setDraft(empty())}>
            {t("New template")}
          </Button>
          {items.map((row) => (
            <Button
              key={row.id}
              disabled={busy}
              variant={row.id === draft.id ? "default" : "outline"}
              onClick={() => {
                setDraft(row);
                setError("");
              }}
            >
              {row.name} · {row.version}
            </Button>
          ))}
        </div>
        <fieldset disabled={busy} className="space-y-3">
          <div className="grid gap-3 md:grid-cols-2">
            {fields.map(([key, label]) => (
              <div key={key}>
                <Label htmlFor={`report-template-${key}`}>{t(label)}</Label>
                <Input
                  id={`report-template-${key}`}
                  value={draft[key]}
                  onChange={(e) => setDraft({ ...draft, [key]: e.target.value })}
                />
              </div>
            ))}
          </div>
          <Label htmlFor="report-template-locale">{t("Report locale")}</Label>
          <Select value={draft.locale || "en"} onValueChange={(locale) => setDraft({ ...draft, locale })}>
            <SelectTrigger id="report-template-locale">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="en">English</SelectItem>
              <SelectItem value="zh-CN">简体中文</SelectItem>
              <SelectItem value="tr">Türkçe</SelectItem>
              <SelectItem value="vi">Tiếng Việt</SelectItem>
            </SelectContent>
          </Select>
          <Label htmlFor="report-template-logo">{t("Report logo")}</Label>
          <Input
            id="report-template-logo"
            type="file"
            accept="image/png,image/jpeg"
            onChange={(e) => {
              void logo(e.target.files?.[0]).catch((err) => setError(String(err)));
              e.target.value = "";
            }}
          />
          {draft.logo && (
            <div className="flex items-center gap-3">
              <img
                alt={t("Report logo")}
                className="max-h-20 max-w-64 object-contain"
                src={`data:image/${draft.logo.startsWith("/9j/") ? "jpeg" : "png"};base64,${draft.logo}`}
              />
              <Button variant="ghost" onClick={() => setDraft({ ...draft, logo: "" })}>
                {t("Remove logo")}
              </Button>
            </div>
          )}
          <div className="flex gap-2">
            <Button
              disabled={!draft.name.trim()}
              onClick={() =>
                void action(async () => {
                  setDraft(await reportAPI.saveTemplate(draft));
                  toast.success(t("Report template saved"));
                })
              }
            >
              {t("Save")}
            </Button>
            {draft.id > 0 && (
              <Button
                variant="destructive"
                onClick={() => {
                  if (window.confirm(t("Delete this report template?")))
                    void action(async () => {
                      await reportAPI.deleteTemplate(draft);
                      setDraft(empty());
                    });
                }}
              >
                {t("Delete")}
              </Button>
            )}
          </div>
        </fieldset>
      </CardContent>
    </Card>
  );
}

export function ReportTemplatePicker({
  value,
  onChange,
}: {
  value: ReportTemplate | null;
  onChange: (row: ReportTemplate | null) => void;
}) {
  const [items, setItems] = React.useState<ReportTemplate[]>([]);
  const [error, setError] = React.useState("");
  React.useEffect(() => {
    let active = true;
    reportAPI
      .templates()
      .then((rows) => {
        if (active) setItems(rows);
      })
      .catch((err) => {
        if (active) setError(err instanceof Error ? t(err.message) : t("Failed to load report templates"));
      });
    return () => {
      active = false;
    };
  }, []);
  return (
    <div className="space-y-2">
      <Label htmlFor="word-template-choice">{t("Word report template")}</Label>
      <Select
        value={value ? `${value.id}:${value.version}` : "default"}
        onValueChange={(key) => onChange(items.find((row) => `${row.id}:${row.version}` === key) ?? null)}
      >
        <SelectTrigger id="word-template-choice">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="default">{t("Default report template")}</SelectItem>
          {items.map((row) => (
            <SelectItem key={row.id} value={`${row.id}:${row.version}`}>
              {row.name} · {row.version}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {error && (
        <p role="alert" className="text-destructive text-sm">
          {error}
        </p>
      )}
    </div>
  );
}
