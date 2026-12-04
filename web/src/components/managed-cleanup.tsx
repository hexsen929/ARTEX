"use client";

import * as React from "react";
import { toast } from "sonner";
import { t } from "@/i18n";
import { http } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";

const send = <T,>(path: string, method: string, value: unknown) =>
  http<T>(path, { method, body: JSON.stringify(value) });

function useAction() {
  const [busy, setBusy] = React.useState(false);
  const [error, setError] = React.useState("");
  async function action(run: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await run();
    } catch (err) {
      setError(err instanceof Error ? t(err.message) : String(err));
    } finally {
      setBusy(false);
    }
  }
  return { busy, error, action };
}

export function ManagedCleanup() {
  const { busy, error, action } = useAction();
  const [cleanup, setCleanup] = React.useState<{
    items: { key: string; label: string; hint: string; count: number; bytes: number }[];
    scan_token: string;
    total_count: number;
    total_bytes: number;
  } | null>(null);
  const [selectedCleanup, setSelectedCleanup] = React.useState<string[]>([]);
  return (
    <div className="min-w-0 space-y-3">
      {error && <p role="alert" className="text-destructive text-sm">{error}</p>}
      <Card>
        <CardHeader>
          <CardTitle>{t("Managed residue cleanup")}</CardTitle>
          <CardDescription>
            {t(
              "Scan orphan task and conversation files, then explicitly select categories. Active records, symlinks, changed files and open files are retained.",
            )}
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <Button
            variant="outline"
            disabled={busy}
            onClick={() =>
              void action(async () => {
                setCleanup(await http("/maintenance/cleanup"));
                setSelectedCleanup([]);
              })
            }
          >
            {t("Scan managed residues")}
          </Button>
          {cleanup && (
            <>
              <p className="text-sm">
                {t("{count} cleanup candidates", { count: cleanup.total_count })} ·{" "}
                {cleanup.total_bytes.toLocaleString()} B
              </p>
              {cleanup.items.map((row) => (
                <label key={row.key} className="flex items-start gap-3 rounded-md border p-3">
                  <input
                    type="checkbox"
                    disabled={busy || row.count === 0}
                    checked={selectedCleanup.includes(row.key)}
                    onChange={(event) =>
                      setSelectedCleanup(
                        event.target.checked
                          ? [...selectedCleanup, row.key]
                          : selectedCleanup.filter((key) => key !== row.key),
                      )
                    }
                  />
                  <span className="text-sm">
                    {t(row.label)} · {row.count} · {row.bytes.toLocaleString()} B
                    <span className="block text-muted-foreground text-xs">{t(row.hint)}</span>
                  </span>
                </label>
              ))}
              <Button
                variant="destructive"
                disabled={busy || selectedCleanup.length === 0}
                onClick={() => {
                  if (window.confirm(t("Delete the selected managed residues?")))
                    void action(async () => {
                      await send("/maintenance/cleanup", "POST", {
                        keys: selectedCleanup,
                        scan_token: cleanup.scan_token,
                      });
                      setCleanup(null);
                      setSelectedCleanup([]);
                      toast.success(t("Managed residues removed"));
                    });
                }}
              >
                {t("Remove selected residues")}
              </Button>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
