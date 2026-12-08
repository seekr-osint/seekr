import { lazy, type ComponentType, type ReactNode } from "react";
import {
  AtSign,
  Archive,
  VenetianMask,
  GitCommitHorizontal,
  Globe,
  Hash,
  Inbox,
  MessageSquare,
  Network,
  Phone,
  Search,
} from "lucide-react";

export interface ToolDef {
  id: string;
  label: string;
  description: string;
  icon: ReactNode;
  component: ComponentType;
}

export const TOOLS: ToolDef[] = [
  { id: "username", label: "Username scan", description: "Find accounts with a username", icon: <Hash />, component: lazy(() => import("../pages/tools/UsernameTool")) },
  { id: "email", label: "Email lookup", description: "Accounts, keys and breaches of an address", icon: <AtSign />, component: lazy(() => import("../pages/tools/EmailTool")) },
  { id: "phone", label: "Phone lookup", description: "Country, carrier and line type", icon: <Phone />, component: lazy(() => import("../pages/tools/PhoneTool")) },
  { id: "ip", label: "IP lookup", description: "Geolocation, network owner, reverse DNS", icon: <Network />, component: lazy(() => import("../pages/tools/IPTool")) },
  { id: "domain", label: "Domain & WHOIS", description: "DNS, registration, subdomains", icon: <Globe />, component: lazy(() => import("../pages/tools/DomainTool")) },
  { id: "github", label: "GitHub emails", description: "Addresses from a user's commits", icon: <GitCommitHorizontal />, component: lazy(() => import("../pages/tools/GitHubTool")) },
  { id: "search", label: "Search & dorks", description: "Web search and search operators", icon: <Search />, component: lazy(() => import("../pages/tools/SearchTool")) },
  { id: "telegram", label: "Telegram channels", description: "Read public channel history", icon: <MessageSquare />, component: lazy(() => import("../pages/tools/TelegramTool")) },
  { id: "wayback", label: "Wayback Machine", description: "Archived copies of a page", icon: <Archive />, component: lazy(() => import("../pages/tools/WaybackTool")) },
  { id: "tempmail", label: "Temp mail", description: "Disposable inbox for sign-ups", icon: <Inbox />, component: lazy(() => import("../pages/tools/TempMailTool")) },
  { id: "identity", label: "Sock puppet", description: "Generate a fake identity", icon: <VenetianMask />, component: lazy(() => import("../pages/tools/IdentityTool")) },
];

export function toolById(id: string) {
  return TOOLS.find((t) => t.id === id);
}
