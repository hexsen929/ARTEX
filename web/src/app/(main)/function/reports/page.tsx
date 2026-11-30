"use client";

import * as React from "react";
import { t } from "@/i18n";
import { useQueryState } from "@/hooks/use-query-state";
import { ReportTemplateManager } from "@/components/report-template-manager";
import { FindingCaseManager } from "@/components/finding-case-manager";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

function ReportsPage() {
  const [tab, setTab] = useQueryState("tab", "templates", ["templates", "cases"]);
  return (
    <div className="space-y-4 p-4 lg:p-6">
      <h1 className="font-semibold text-2xl">{t("Reports and finding cases")}</h1>
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="templates">{t("Word report templates")}</TabsTrigger>
          <TabsTrigger value="cases">{t("Finding cases")}</TabsTrigger>
        </TabsList>
        <TabsContent value="templates">
          <ReportTemplateManager />
        </TabsContent>
        <TabsContent value="cases">
          <FindingCaseManager />
        </TabsContent>
      </Tabs>
    </div>
  );
}
export default function Page() {
  return (
    <React.Suspense fallback={<p className="p-6">{t("Loading...")}</p>}>
      <ReportsPage />
    </React.Suspense>
  );
}
