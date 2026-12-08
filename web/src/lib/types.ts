export type PersonKind = "target" | "sockpuppet";
export type AccountStatus = "found" | "confirmed" | "rejected";

export interface Person {
  id: string;
  kind: PersonKind;
  name: string;
  aliases: string[];
  gender: string;
  birthday: string;
  nationality: string;
  ethnicity: string;
  civil_status: string;
  religion: string;
  summary: string;
  notes: string;
  tags: string[];
  avatar_id: string;
  browser_profile: string;
  created_at: string;
  updated_at: string;
}

export interface PersonSummary {
  id: string;
  kind: PersonKind;
  name: string;
  aliases: string[];
  tags: string[];
  avatar_id: string;
  summary: string;
  item_count: number;
  account_count: number;
  updated_at: string;
}

export interface Item {
  id: string;
  person_id: string;
  kind: string;
  value: string;
  label: string;
  start_date: string;
  end_date: string;
  source: string;
  confidence: number;
  status: "confirmed" | "suggested";
  data: Record<string, unknown> & { lookup?: unknown; looked_up_at?: string };
  created_at: string;
  updated_at: string;
}

export interface Account {
  id: string;
  person_id: string;
  service: string;
  username: string;
  url: string;
  status: AccountStatus;
  display_name: string;
  bio: string;
  avatar_url: string;
  data: Record<string, unknown>;
  created_at: string;
  checked_at: string;
}

export interface AccountSnapshot {
  id: string;
  account_id: string;
  display_name: string;
  bio: string;
  avatar_url: string;
  data: Record<string, unknown>;
  taken_at: string;
}

export interface RelationView {
  id: string;
  person_id: string;
  other_id: string;
  type: string;
  note: string;
  created_at: string;
  other_name: string;
  outgoing: boolean;
}

export interface Organization {
  id: string;
  name: string;
  kind: string;
  website: string;
  location: string;
  description: string;
  notes: string;
  tags: string[];
  created_at: string;
  updated_at: string;
  member_count: number;
}

export interface MembershipView {
  id: string;
  org_id: string;
  person_id: string;
  role: string;
  start_date: string;
  end_date: string;
  note: string;
  created_at: string;
  org_name: string;
  person_name: string;
}

export interface MediaInfo {
  id: string;
  person_id: string;
  mime: string;
  size: number;
  sha256: string;
  caption: string;
  source: string;
  created_at: string;
  meta: { width?: number; height?: number; exif?: Record<string, string>; gps?: { latitude: number; longitude: number; altitude?: number } };
  phash: string;
}

export interface PersonDetail extends Person {
  items: Item[];
  accounts: Account[];
  relations: RelationView[];
  memberships: MembershipView[];
  media: MediaInfo[];
}

export interface User {
  id: string;
  username: string;
  role: "admin" | "member";
  created_at: string;
}

export interface Info {
  version: string;
  schema_version: number;
  auth_enabled: boolean;
  needs_setup?: boolean;
  user?: User;
  item_kinds: string[];
  relation_types: string[];
  admin?: boolean;
  unread_alerts?: number;
}

export interface ScanResult {
  service: string;
  category: string;
  username: string;
  url: string;
  status: "found" | "not_found" | "error" | "skipped";
  error?: string;
  display_name?: string;
  bio?: string;
  avatar_url?: string;
  fields?: Record<string, string>;
}

export interface EmailResult {
  email: string;
  valid: boolean;
  local: string;
  domain: string;
  provider?: string;
  disposable: boolean;
  mx: string[];
  accepts_mail: boolean;
  gravatar?: { avatar_url: string; profile_url?: string; display_name?: string; location?: string; description?: string };
  hits: { service: string; url?: string; username?: string; detail?: string }[];
  breaches: { name: string }[];
  errors?: Record<string, string>;
  hibp?: { Name: string; Title: string; Domain: string; BreachDate: string; DataClasses: string[]; IsVerified: boolean }[];
  hunter?: { status: string; result: string; score: number; disposable: boolean; webmail: boolean; accept_all: boolean; sources: { domain: string; uri: string }[] };
}

export interface PhoneResult {
  input: string;
  valid: boolean;
  possible: boolean;
  e164?: string;
  international?: string;
  national?: string;
  country_code?: number;
  region?: string;
  location?: string;
  carrier?: string;
  line_type?: string;
  time_zones?: string[];
  links: { name: string; url: string; note?: string }[];
  error?: string;
}

export interface Geo {
  country: string;
  country_code: string;
  region: string;
  city: string;
  postal: string;
  latitude: number;
  longitude: number;
  time_zone: string;
  asn: number;
  org: string;
  isp: string;
}

export interface IPResult {
  ip: string;
  valid: boolean;
  version?: number;
  private: boolean;
  hostnames: string[];
  geo?: Geo;
  network?: { name: string; handle: string; range: string; country: string; type: string; orgs: string[]; abuse: string[] };
  errors?: Record<string, string>;
  shodan?: { ports: number[]; hostnames: string[]; os?: string; org?: string; vulns?: string[]; tags?: string[]; last_update?: string };
  censys?: { port: number; service_name: string; transport_protocol: string }[];
}

export interface DomainResult {
  domain: string;
  valid: boolean;
  dns: { a: string[]; aaaa: string[]; cname?: string; mx: string[]; ns: string[]; txt: string[] };
  registration?: {
    registrar?: string;
    registrant?: string;
    created?: string;
    updated?: string;
    expires?: string;
    status: string[];
    nameservers: string[];
  };
  subdomains: string[];
  errors?: Record<string, string>;
}

export interface GraphData {
  nodes: { id: string; type: "person" | "sockpuppet" | "organization" | "identifier"; label: string; ref?: string; avatar_id?: string; kind?: string }[];
  edges: { from: string; to: string; type: "relation" | "membership" | "identifier"; label: string }[];
}

export interface MapData {
  points: {
    item_id: string;
    person_id: string;
    person_name: string;
    ip: string;
    latitude: number;
    longitude: number;
    city: string;
    country: string;
    org: string;
  }[];
  pending: { item_id: string; ip: string; person_id: string; person_name: string }[];
}

export interface Settings {
  phone_region: string;
  graph_physics: boolean;
  [key: string]: string | boolean;
}

export interface Identity {
  first_name: string;
  last_name: string;
  name: string;
  gender: string;
  birthday: string;
  age: number;
  country: string;
  city: string;
  occupation: string;
  usernames: string[];
  password: string;
  bio: string;
}

export interface Mailbox {
  address: string;
  password: string;
  token: string;
}

export interface MailSummary {
  id: string;
  from: string;
  from_name: string;
  subject: string;
  intro: string;
  seen: boolean;
  created_at: string;
}

export interface Mail extends MailSummary {
  to: string[];
  text: string;
  html: string[];
}

export interface Case {
  id: string;
  name: string;
  status: "open" | "closed";
  description: string;
  purpose: string;
  legal_basis: string;
  visibility: "everyone" | "members";
  proxy: string;
  retention_until: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  people_count: number;
  evidence_count: number;
}

export interface CaseMember {
  user_id: string;
  username: string;
  role: "viewer" | "editor";
}

export interface Evidence {
  id: string;
  case_id: string;
  person_id: string;
  person_name: string;
  url: string;
  final_url: string;
  title: string;
  note: string;
  status_code: number;
  headers: Record<string, string>;
  html_size: number;
  html_sha256: string;
  has_screenshot: boolean;
  screenshot_sha256: string;
  captured_by: string;
  captured_at: string;
}

export interface CaseDetail {
  case: Case;
  people: PersonSummary[];
  members: CaseMember[];
  evidence: Evidence[];
  can_edit: boolean;
  can_manage: boolean;
  expired: boolean;
}

export interface TimelineEntry {
  date: string;
  kind: string;
  title: string;
  detail: string;
  person_id: string;
  person_name: string;
  ref_id: string;
  url: string;
}

export interface Monitor {
  id: string;
  person_id: string;
  person_name: string;
  kind: "account" | "username" | "domain" | "telegram" | "wayback";
  target: string;
  label: string;
  interval_hours: number;
  enabled: boolean;
  state: Record<string, unknown>;
  last_run: string;
  last_error: string;
  created_at: string;
}

export interface AlertT {
  id: string;
  monitor_id: string;
  person_id: string;
  person_name: string;
  title: string;
  detail: string;
  url: string;
  read: boolean;
  created_at: string;
}

export interface LinkSuggestion {
  person_id: string;
  person_name: string;
  person_kind: PersonKind;
  reasons: string[];
  score: number;
}

export interface Transform {
  id: string;
  name: string;
  description: string;
  input: string[];
  network: boolean;
}

export interface APIToken {
  id: string;
  name: string;
  prefix: string;
  scope: "read" | "write";
  user_id: string;
  username: string;
  created_at: string;
  last_used_at: string;
}

export interface AuditEntry {
  id: number;
  at: string;
  actor: string;
  via: string;
  action: string;
  target: string;
  status: number;
  detail: string;
}

export interface ServiceHealth {
  service: string;
  last_status: string;
  last_error: string;
  last_checked: string;
  last_ok: string;
  error_streak: number;
  checks: number;
  errors: number;
}

export interface SimilarImage {
  media_id: string;
  person_id: string;
  person_name: string;
  distance: number;
}
