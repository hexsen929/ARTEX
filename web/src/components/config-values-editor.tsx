"use client";

import * as React from "react";
import { PlusIcon, Trash2Icon } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { StoredValueInput } from "@/components/stored-value-input";
import { t } from "@/i18n";

export function ConfigValuesEditor({ id, value, onChange, reveal }: {
  id: string;
  value: Record<string, string>;
  onChange: (value: Record<string, string>) => void;
  reveal?: { identity: string; load: (key: string) => Promise<string> };
}) {
  const [name, setName] = React.useState("");
  const [entryValue, setEntryValue] = React.useState("");
  const [error, setError] = React.useState("");

  function add() {
    const key = name.trim();
    if (!key || /[=\r\n\x00]/.test(key)) {
      setError(t("Enter a valid configuration name."));
      return;
    }
    if (Object.hasOwn(value, key)) {
      setError(t("This configuration name already exists."));
      return;
    }
    onChange({ ...value, [key]: entryValue });
    setName(""); setEntryValue(""); setError("");
  }

  return (
    <div className="grid min-w-0 gap-3" id={id}>
      {Object.entries(value).map(([key, current], index) => (
        <div key={key} className="grid min-w-0 gap-1 rounded-md border p-2">
          <div className="flex min-w-0 items-center justify-between gap-2">
            <Label htmlFor={`${id}-${index}`} className="min-w-0 break-all font-mono text-xs">{key}</Label>
            <Button type="button" size="icon" variant="ghost" aria-label={t("Remove {name}", { name: key })}
              onClick={() => { const next = { ...value }; delete next[key]; onChange(next); }}>
              <Trash2Icon className="size-3.5" />
            </Button>
          </div>
          <StoredValueInput id={`${id}-${index}`} aria-label={key} value={current}
            reveal={reveal ? { identity: `${reveal.identity}:${key}`, load: () => reveal.load(key) } : undefined}
            onValueChange={(next) => onChange({ ...value, [key]: next })} />
        </div>
      ))}
      <div className="grid min-w-0 gap-2 rounded-md border border-dashed p-2">
        <Label htmlFor={`${id}-new-name`}>{t("Add configuration value")}</Label>
        <Input id={`${id}-new-name`} aria-label={t("Configuration name")} placeholder="KEY"
          value={name} onChange={(event) => setName(event.target.value)} />
        <Input id={`${id}-new-value`} aria-label={t("Configuration value")} placeholder="VALUE"
          autoComplete="new-password" value={entryValue} onChange={(event) => setEntryValue(event.target.value)} />
        {error && <p role="alert" className="text-destructive text-xs">{error}</p>}
        <Button type="button" variant="outline" size="sm" onClick={add}><PlusIcon />{t("Add")}</Button>
      </div>
    </div>
  );
}
