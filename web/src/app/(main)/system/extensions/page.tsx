"use client";

import * as React from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { t } from "@/i18n";

export default function ExtensionsPage() {
  const router = useRouter();
  React.useEffect(() => {
    router.replace("/system/agents/");
  }, [router]);
  return <Link href="/system/agents/">{t("Agent")}</Link>;
}
