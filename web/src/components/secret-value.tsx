"use client";

import * as React from "react";
import { CopyIcon, EyeIcon, EyeOffIcon } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { t } from "@/i18n";

// Viewing never writes a plaintext value into the editable form or list cache.
// The value lives only in this mounted view and is discarded on Hide/unmount.
export function SecretValue({ identity, label, loadValue }: {
  identity: string;
  label: string;
  loadValue: () => Promise<string>;
}) {
  const [value, setValue] = React.useState<string | null>(null);
  const [busy, setBusy] = React.useState(false);
  const sequence = React.useRef(0);
  React.useEffect(() => {
    sequence.current++;
    setValue(null); setBusy(false);
    return () => { sequence.current++; };
  }, [identity]);

  async function read(copy: boolean) {
    if (busy) return;
    if (!copy && value !== null) { sequence.current++; setValue(null); return; }
    const request = ++sequence.current;
    setBusy(true);
    try {
      const plain = value ?? await loadValue();
      if (sequence.current !== request) return;
      if (copy) {
        await navigator.clipboard.writeText(plain);
        if (sequence.current === request) toast.success(t("Copied"));
      } else setValue(plain);
    } catch {
      if (sequence.current === request) toast.error(t("Could not read or copy the saved value."));
    } finally {
      if (sequence.current === request) setBusy(false);
    }
  }

  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5" data-testid="secret-value">
      {value === null ? <span className="text-muted-foreground text-xs">{t("stored, hidden")}</span>
        : <code className="max-w-full whitespace-pre-wrap break-all rounded bg-muted px-2 py-1 text-xs">{value || t("(empty)")}</code>}
      <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => void read(false)}
        aria-label={value === null ? t("View {name}", { name: label }) : t("Hide {name}", { name: label })}>
        {value === null ? <EyeIcon className="size-3.5" /> : <EyeOffIcon className="size-3.5" />}
        {value === null ? t("View") : t("Hide")}
      </Button>
      <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={() => void read(true)}
        aria-label={t("Copy {name}", { name: label })}><CopyIcon className="size-3.5" />{t("Copy")}</Button>
    </div>
  );
}
