import {
  Activity,
  Ban,
  BellRing,
  Bot,
  BookOpen,
  Brain,
  Bug,
  ClipboardList,
  CalendarClock,
  FolderOpen,
  FolderSync,
  Globe,
  LayoutDashboard,
  type LucideIcon,
  MessageSquare,
  Network,
  Plug,
  Radio,
  ScrollText,
  Send,
  Settings2,
  ShieldAlert,
  Sword,
  Sparkles,
  Target,
  Terminal,
  Trash2,
  Wrench,
} from "lucide-react";

import { t } from "@/i18n";

export type NavBadge = "new" | "soon";

export interface NavSubItem {
  id: string;
  title: string;
  url: string;
  icon?: LucideIcon;
  badge?: NavBadge;
  disabled?: boolean;
  newTab?: boolean;
}

interface NavItemBase {
  id: string;
  title: string;
  icon?: LucideIcon;
  badge?: NavBadge;
  disabled?: boolean;
  newTab?: boolean;
}

export interface NavMainLinkItem extends NavItemBase {
  url: string;
  subItems?: never;
}

export interface NavMainParentItem extends NavItemBase {
  subItems: NavSubItem[];
}

export type NavMainItem = NavMainLinkItem | NavMainParentItem;

export interface NavGroup {
  id: number;
  label?: string;
  items: NavMainItem[];
}

export const sidebarItems: NavGroup[] = [
  {
    id: 1,
    label: t("Overview"),
    items: [
      { id: "dashboard", title: t("Dashboard"), url: "/dashboard", icon: LayoutDashboard },
      { id: "chat", title: t("Chat"), url: "/chat", icon: MessageSquare },
    ],
  },
  {
    id: 2,
    label: t("Tasks"),
    items: [
      { id: "tasks", title: t("Tasks"), url: "/function/tasks", icon: Target },
      { id: "schedules", title: t("Calendar task plans"), url: "/function/schedules", icon: CalendarClock },
    ],
  },
  {
    id: 3,
    label: t("Findings"),
    items: [
      { id: "findings", title: t("Findings"), url: "/function/findings", icon: Bug },
      { id: "reports", title: t("Reports and finding cases"), url: "/function/reports", icon: ClipboardList },
    ],
  },
  {
    id: 4,
    label: t("Assets"),
    items: [
      { id: "assets", title: t("Assets"), url: "/function/assets", icon: Network },
      { id: "sync", title: t("Asset Sync"), url: "/function/sync", icon: FolderSync },
    ],
  },
  {
    id: 5,
    label: t("Control channels and VPS"),
    items: [
      { id: "intranet", title: t("Intranet workspace"), url: "/function/intranet", icon: Network },
      { id: "control", title: t("Control channels and VPS"), url: "/function/control", icon: Terminal },
    ],
  },
  {
    id: 6,
    label: t("Tools"),
    items: [
      { id: "traffic", title: t("Traffic"), url: "/function/traffic", icon: Activity },
      { id: "browser", title: t("Browser"), url: "/function/browser", icon: Globe },
      { id: "commands", title: t("Tool Execution"), url: "/function/commands", icon: Terminal },
      { id: "workspace", title: t("Workspace"), url: "/function/workspace", icon: FolderOpen },
      { id: "tools", title: t("Tools"), url: "/system/tools", icon: Wrench },
    ],
  },
  {
    id: 7,
    label: t("Knowledge"),
    items: [
      { id: "references", title: t("Reference library"), url: "/function/references", icon: BookOpen },
      { id: "memories", title: t("Experience and memory"), url: "/function/memories", icon: Brain },
      { id: "poc-library", title: t("POC library"), url: "/system/kb", icon: BookOpen },
      { id: "eval-library", title: t("Evaluation sample library"), url: "/system/eval", icon: Bug },
      { id: "cve", title: t("CVE"), url: "/system/cve", icon: ShieldAlert },
    ],
  },
  {
    id: 8,
    label: t("AI configuration"),
    items: [
      { id: "llm", title: t("LLM"), url: "/system/llm", icon: Brain },
      { id: "agents", title: t("Agent"), url: "/system/agents", icon: Bot },
      { id: "mcp", title: t("MCP"), url: "/system/mcp", icon: Plug },
      { id: "skills", title: t("Skill"), url: "/system/skills", icon: Sparkles },
      { id: "llm-records", title: t("LLM Recording"), url: "/function/llm-records", icon: Radio },
    ],
  },
  {
    id: 9,
    label: t("System"),
    items: [
      { id: "notify", title: t("Notifications"), url: "/system/notify", icon: BellRing },
      { id: "proxy-pool", title: t("HTTP / SOCKS proxy pool"), url: "/system/proxy-pool", icon: Network },
      { id: "chat-bridge", title: t("Chat bot"), url: "/system/chat-bridge", icon: Send },
      { id: "armor", title: "破甲模式", url: "/armor", icon: Sword },
      { id: "intercept", title: t("Interception Rules"), url: "/system/intercept", icon: ShieldAlert },
      { id: "asset-intercept", title: t("Asset Interception"), url: "/system/intercept/assets", icon: Ban },
      { id: "approvals", title: t("Approval Records"), url: "/system/intercept/approvals", icon: ClipboardList },
      { id: "cleanup", title: t("Managed residue cleanup"), url: "/system/cleanup", icon: Trash2 },
      { id: "logs", title: t("Logs"), url: "/system/logs", icon: ScrollText },
      { id: "settings", title: t("System Settings"), url: "/system/settings", icon: Settings2 },
    ],
  },
];
