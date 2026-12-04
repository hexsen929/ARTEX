"use client";

import { ManagedCleanup } from "@/components/managed-cleanup";
import { t } from "@/i18n";

export default function CleanupPage() {
  return (
    <div className="min-w-0 space-y-4">
      <h1 className="text-xl font-semibold tracking-tight">{t("Managed residue cleanup")}</h1>
      <ManagedCleanup />
    </div>
  );
}
