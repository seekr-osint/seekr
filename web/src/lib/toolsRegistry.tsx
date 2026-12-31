import { lazy, type ComponentType, type ReactNode } from "react";
import {
  AtSign,
  Archive,
  VenetianMask,
  GitCommitHorizontal,
  FileKey,
  Globe,
  Hash,
  Inbox,
  MessageSquare,
  Network,
  Phone,
  Search,
  Shuffle,
  Bitcoin,
  Building2,
  ShieldAlert,
  ImageIcon,
  FileText,
  Code,
  Users,
  Sun,
  Terminal,
  Video,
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
  { id: "permutations", label: "Username permutations", description: "Likely usernames and emails for a name", icon: <Shuffle />, component: lazy(() => import("../pages/tools/PermutationsTool")) },
  { id: "leaks", label: "Breaches & leaks", description: "HIBP and Intelligence X (API keys)", icon: <ShieldAlert />, component: lazy(() => import("../pages/tools/LeaksTool")) },
  { id: "image", label: "Image analysis", description: "EXIF, GPS, similar images, reverse search", icon: <ImageIcon />, component: lazy(() => import("../pages/tools/ImageTool")) },
  { id: "video", label: "Video analysis", description: "Transcript, people and location of a video", icon: <Video />, component: lazy(() => import("../pages/tools/VideoTool")) },
  { id: "document", label: "Document metadata", description: "Authors and software in PDFs and Office files", icon: <FileText />, component: lazy(() => import("../pages/tools/DocumentTool")) },
  { id: "code", label: "Code & paste search", description: "Mentions in public code and Pastebin dumps", icon: <Code />, component: lazy(() => import("../pages/tools/CodeTool")) },
  { id: "social", label: "Social connections", description: "Followers and mutuals on Mastodon, Bluesky, GitHub", icon: <Users />, component: lazy(() => import("../pages/tools/SocialTool")) },
  { id: "sun", label: "Sun & shadows", description: "Check a photo's time from its shadows", icon: <Sun />, component: lazy(() => import("../pages/tools/SunTool")) },
  { id: "company", label: "Company search", description: "GLEIF and OpenCorporates registers", icon: <Building2 />, component: lazy(() => import("../pages/tools/CompanyTool")) },
  { id: "crypto", label: "Crypto wallet", description: "Balance and activity of an address", icon: <Bitcoin />, component: lazy(() => import("../pages/tools/CryptoTool")) },
  { id: "github", label: "GitHub emails", description: "Addresses from a user's commits", icon: <GitCommitHorizontal />, component: lazy(() => import("../pages/tools/GitHubTool")) },
  { id: "github-dotfiles", label: "GitHub dotfiles", description: "Secrets committed in a user's dotfiles", icon: <FileKey />, component: lazy(() => import("../pages/tools/DotfilesTool")) },
  { id: "search", label: "Search & dorks", description: "Web search and search operators", icon: <Search />, component: lazy(() => import("../pages/tools/SearchTool")) },
  { id: "telegram", label: "Telegram channels", description: "Read public channel history", icon: <MessageSquare />, component: lazy(() => import("../pages/tools/TelegramTool")) },
  { id: "wayback", label: "Wayback Machine", description: "Archived copies of a page", icon: <Archive />, component: lazy(() => import("../pages/tools/WaybackTool")) },
  { id: "tempmail", label: "Temp mail", description: "Disposable inbox for sign-ups", icon: <Inbox />, component: lazy(() => import("../pages/tools/TempMailTool")) },
  { id: "external", label: "External tools", description: "Sherlock, Maigret, holehe, GHunt, theHarvester and more", icon: <Terminal />, component: lazy(() => import("../pages/tools/ExternalTool")) },
  { id: "identity", label: "Sock puppet", description: "Generate a fake identity", icon: <VenetianMask />, component: lazy(() => import("../pages/tools/IdentityTool")) },
];

export function toolById(id: string) {
  return TOOLS.find((t) => t.id === id);
}
