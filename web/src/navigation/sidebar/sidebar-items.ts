import {
  Activity,
  Ban,
  BellRing,
  Bot,
  Box,
  Brain,
  Bug,
  CalendarClock,
  ClipboardList,
  FolderOpen,
  FolderSync,
  LayoutDashboard,
  type LucideIcon,
  MessageSquare,
  Network,
  Plug,
  Radio,
  Repeat,
  ScrollText,
  Settings2,
  ShieldAlert,
  Sparkles,
  Target,
  Terminal,
  Wrench,
} from "lucide-react";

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
    label: "Function",
    items: [
      { id: "dashboard", title: "Dashboard", url: "/dashboard", icon: LayoutDashboard },
      { id: "chat", title: "dialogue", url: "/chat", icon: MessageSquare },
      { id: "tasks", title: "Task", url: "/function/tasks", icon: Target },
      { id: "schedules", title: "Scheduled tasks", url: "/function/schedules", icon: CalendarClock },
      { id: "findings", title: "discover", url: "/function/findings", icon: Bug },
      { id: "traffic", title: "traffic", url: "/function/traffic", icon: Activity },
      { id: "repeater", title: "Request resend", url: "/function/repeater", icon: Repeat },
      { id: "commands", title: "tool execution", url: "/function/commands", icon: Terminal },
      { id: "llm-records", title: "LLM recording", url: "/function/llm-records", icon: Radio },
      { id: "assets", title: "assets", url: "/function/assets", icon: Network },
      { id: "sync", title: "Asset synchronization", url: "/function/sync", icon: FolderSync },
      { id: "workspace", title: "workspace", url: "/function/workspace", icon: FolderOpen },
    ],
  },
  {
    id: 2,
    label: "system",
    items: [
      { id: "llm", title: "LLM", url: "/system/llm", icon: Brain },
      { id: "agents", title: "Agent", url: "/system/agents", icon: Bot },
      { id: "mcp", title: "MCP", url: "/system/mcp", icon: Plug },
      { id: "skills", title: "Skill", url: "/system/skills", icon: Sparkles },
      { id: "tools", title: "Tools", url: "/system/tools", icon: Wrench },
      { id: "notify", title: "Push notification", url: "/system/notify", icon: BellRing },
      { id: "intercept", title: "interception rules", url: "/system/intercept", icon: ShieldAlert },
      { id: "asset-intercept", title: "Asset interception", url: "/system/intercept/assets", icon: Ban },
      { id: "approvals", title: "Approval records", url: "/system/intercept/approvals", icon: ClipboardList },
      { id: "sandbox", title: "sandbox container", url: "/system/sandbox", icon: Box },
      { id: "proxy", title: "Agency and Export", url: "/system/proxy", icon: Radio },
      { id: "logs", title: "Log", url: "/system/logs", icon: ScrollText },
      { id: "settings", title: "System configuration", url: "/system/settings", icon: Settings2 },
    ],
  },
];

// Rebuild display labels when the active language changes; IDs and URLs stay stable.
export function getSidebarItems(t: (key: string) => string): NavGroup[] {
  return sidebarItems.map((group) => ({
    ...group,
    label: t(group.id === 1 ? "nav.features" : "nav.system"),
    items: group.items.map((item) => ({
      ...item,
      title: t(`nav.${item.id}`),
      ...(item.subItems ? { subItems: item.subItems.map((sub) => ({ ...sub, title: t(`nav.${sub.id}`) })) } : {}),
    })),
  }));
}
