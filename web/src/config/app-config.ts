import packageJson from "../../package.json";

import { t } from "@/i18n";

const currentYear = new Date().getFullYear();

export const APP_CONFIG = {
  name: "OpenAI",
  version: packageJson.version,
  copyright: `© ${currentYear}, OpenAI.`,
  meta: {
    title: t("OpenAI — Autonomous Penetration Testing Console"),
    description: t("Console for the LLM-driven autonomous penetration testing system"),
  },
};
