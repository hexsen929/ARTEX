"use client";

import { useEffect, useMemo, useState } from "react";
import { AlertTriangleIcon } from "lucide-react";

import { t } from "@/i18n";
import { http } from "@/lib/api";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";

interface StaticAssessment {
  status: "unknown" | "no_signature_match" | "suspected";
  score: number;
  matches: { signature: string; product: string; score: number; fields: string[] }[];
  observed_fields: string[];
  unknown_fields: string[];
  unknown_reasons?: Record<string, string>;
}

interface StaticAssetSignals {
  asset_id: number;
  label: string;
  status: StaticAssessment["status"];
  score: number;
  signals: { source: string; assessment: StaticAssessment; updated_at: string }[];
}

interface StaticSignalResponse {
  items: StaticAssetSignals[];
  unassessed_services?: number;
  caveat: string;
}

// One batched read for visible service assets, or one task-scoped read. This
// component never sends a probe, mutates a target, or treats zero as low risk.
export function HoneypotWarning({ taskId, assetIds = [], refreshKey = "" }: {
  taskId?: string | number;
  assetIds?: (string | number)[];
  refreshKey?: string | number;
}) {
  const ids = assetIds.map(Number).filter((id) => Number.isSafeInteger(id) && id > 0).sort((a, b) => a - b).slice(0, 200).join(",");
  const endpoint = taskId ? `/tasks/${encodeURIComponent(String(taskId))}/honeypot-signals` : ids ? `/assets/honeypot-signals?ids=${ids}` : "";
  const [result, setResult] = useState<{ endpoint: string; data?: StaticSignalResponse; failed?: boolean }>({ endpoint: "" });
  useEffect(() => {
    if (!endpoint) return;
    const controller = new AbortController();
    http<StaticSignalResponse>(endpoint, { signal: controller.signal }).then((data) => {
      if (!data || !Array.isArray(data.items)) throw new Error("Invalid static signal response");
      if (!controller.signal.aborted) setResult({ endpoint, data });
    }).catch(() => {
      if (!controller.signal.aborted) setResult({ endpoint, failed: true });
    });
    return () => controller.abort();
  }, [endpoint, refreshKey]);
  const data = result.endpoint === endpoint ? result.data : undefined;
  const suspects = useMemo(() => data?.items.filter((asset) => asset.score > 0) ?? [], [data]);
  if (!endpoint) return null;
  return <Alert className={suspects.length ? "border-amber-500/50" : undefined}>
    <AlertTriangleIcon />
    <AlertTitle>{t("Static honeypot signals")}</AlertTitle>
    <AlertDescription>
      <p>{t("Heuristic hints only; missing observations or no match do not establish safety.")}</p>
      {!data ? <p className="text-xs text-muted-foreground">{t("Static signal assessment is unavailable.")}</p> : <>
        {data.unassessed_services ? <p className="text-xs">{t("{count} service assets have no observations.", { count: data.unassessed_services })}</p> : null}
        {!suspects.length ? <p className="text-xs text-muted-foreground">{t("No static signature matches in the available observations.")}</p> : null}
        {data.items.length ? <details className="mt-1 text-xs">
          <summary className="cursor-pointer">{t("{count} asset assessments", { count: data.items.length })}</summary>
          <ul className="mt-2 space-y-2">
            {data.items.map((asset) => <li key={asset.asset_id} className="rounded border p-2">
              <span className="font-mono">#{asset.asset_id} {asset.label}</span>
              <span className="ml-2">{asset.status} · {t("Score")}: {asset.score.toFixed(2)}</span>
              {asset.signals.map((signal) => <div key={signal.source} className="mt-1">
                <span className="text-muted-foreground">{t("Source")}: {signal.source}</span>
                {signal.assessment.matches.map((match) => <p key={match.signature}>{match.signature} ({match.fields.join(", ")})</p>)}
                {signal.assessment.unknown_fields.length ? <p>{t("Unknown fields")}: {signal.assessment.unknown_fields.join(", ")}</p> : null}
                {signal.assessment.unknown_reasons ? Object.entries(signal.assessment.unknown_reasons).map(([field, reason]) => <p key={field} className="text-muted-foreground">{field}: {reason}</p>) : null}
              </div>)}
            </li>)}
          </ul>
        </details> : null}
      </>}
    </AlertDescription>
  </Alert>;
}
