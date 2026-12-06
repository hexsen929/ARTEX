"use client";

import * as React from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { SecretValue } from "@/components/secret-value";
import { t } from "@/i18n";
import { isMaskedValue } from "@/lib/masked-value";

type Props = {
  id?: string;
  "aria-label"?: string;
  value: string;
  onValueChange: (value: string) => void;
  placeholder?: string;
  disabled?: boolean;
  multiline?: boolean;
  secret?: boolean;
  className?: string;
  reveal?: { identity: string; load: () => Promise<string> };
};

export function StoredValueInput({ value, onValueChange, multiline, secret, className, reveal, ...props }: Props) {
  const masked = isMaskedValue(value);
  const input = {
    ...props,
    value: masked ? "" : value,
    placeholder: masked ? t("Saved · enter a new value to replace") : props.placeholder,
    onChange: (event: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) => onValueChange(event.target.value),
    autoComplete: "new-password",
    spellCheck: false,
    "data-1p-ignore": "true",
    "data-lpignore": "true",
    className: "min-w-0 font-mono text-xs",
  };
  return (
    <div className={`min-w-0 flex-1 space-y-1 ${className ?? ""}`}>
      <div className="flex min-w-0 items-start gap-2">
        {multiline ? <Textarea {...input} rows={2} /> : <Input {...input} type={secret ? "password" : "text"} />}
        {masked && (
          <Button type="button" variant="outline" size="sm" disabled={props.disabled}
            aria-label={t("Clear saved value for {name}", { name: props["aria-label"] ?? props.id ?? "" })}
            onClick={() => onValueChange("")}>
            {t("Clear")}
          </Button>
        )}
      </div>
      {masked && reveal && <SecretValue key={reveal.identity} identity={reveal.identity}
        label={props["aria-label"] ?? props.id ?? ""} loadValue={reveal.load} />}
      {masked && <p className="text-muted-foreground text-xs">{t("Saved value is retained until you replace or clear it.")}</p>}
    </div>
  );
}
