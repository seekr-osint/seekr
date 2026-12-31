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

/** A report an AI client wrote about its work on a person. */
export interface AILogEntry {
  id: string;
  person_id: string;
  source: string;
  text: string;
  /** A timestamp, or only a date for entries moved out of old notes. */
  created_at: string;
  /** Everything still open after the work; missing if the report did not say. */
  open_questions?: string[];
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
  /** The line of the notes a search found. */
  note_match?: string;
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
  /** Stored copy of the profile picture, when there is one. */
  avatar_id?: string;
  avatar_saved_at?: string;
}

export interface ChannelOptions {
  max_videos: number;
  max_mb: number;
  max_total_mb: number;
  max_minutes: number;
  quality: string;
  since: string;
  shorts: boolean;
  every_hours: number;
}

export interface ChannelVideo {
  id: string;
  video_id: string;
  title: string;
  url: string;
  duration_seconds: number;
  uploaded: string;
  status: "saved" | "skipped" | "removed";
  note: string;
  size: number;
  sha256: string;
  created_at: string;
}

export interface ChannelState {
  job: { options: ChannelOptions; auto: boolean; last_run: string; last_note: string; last_error: string };
  videos: ChannelVideo[];
  run: { state: string; done: number; total: number } | null;
  channel_url: string;
  yt_dlp: boolean;
  ffmpeg: boolean;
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
  meta: {
    width?: number;
    height?: number;
    exif?: Record<string, string>;
    gps?: { latitude: number; longitude: number; altitude?: number };
    /** Every place the picture was found; the same picture is stored once. */
    seen_at?: ImageSighting[];
    /** For a discovered image, how its face matched the person's confirmed photos. */
    face_match?: FaceVerify;
  };
  phash: string;
  /** 'confirmed' (trusted face reference) or 'pending' (discovered, awaiting review). */
  review: string;
}

export interface ImageSighting {
  image_url?: string;
  page_url?: string;
  caption?: string;
  by?: string;
  at: string;
}

/** Result of saving an image: duplicate when the person already had the picture. */
export interface SavedImage extends MediaInfo {
  duplicate?: boolean;
  replaced?: boolean;
  face_match?: FaceVerify;
}

export interface ProfileSuggestion {
  id: string;
  person_id: string;
  field: "aliases" | "birthday" | "gender" | "nationality" | "ethnicity" | "civil_status" | "religion";
  value: string;
  reason: string;
  confidence: number;
  source: string;
  status: "pending" | "accepted" | "rejected";
  created_at: string;
  current: string;
}

/** A short fact an AI client proposes for the notes. */
export interface NoteSuggestion {
  id: string;
  text: string;
  source_url: string;
  source: string;
  created_at: string;
}

/** A new person an AI client suggests because of a relation or a shared case. */
export interface PersonSuggestion {
  id: string;
  name: string;
  summary: string;
  relation: string;
  case_id: string;
  identifiers: { kind: string; value: string }[];
  reason: string;
  source_url: string;
  confidence: number;
  source: string;
  matches: { id: string; name: string }[];
}

/** The notes of a person after one change. */
export interface NoteVersion {
  id: string;
  notes: string;
  author: string;
  created_at: string;
}

export interface PersonDetail extends Person {
  profile_suggestions?: ProfileSuggestion[];
  note_suggestions?: NoteSuggestion[];
  person_suggestions?: PersonSuggestion[];
  cases?: { id: string; name: string }[];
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
  /** Set in the user list: two-factor login is on. */
  two_factor?: boolean;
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
  /** Set when single sign-on is configured and usable. */
  sso?: { name: string };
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
  edges: { from: string; to: string; type: "relation" | "membership" | "identifier" | "transaction"; label: string }[];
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
  photos: { media_id: string; person_id: string; person_name: string; caption: string; latitude: number; longitude: number; taken?: string }[];
  places: { item_id: string; person_id: string; person_name: string; label: string; latitude: number; longitude: number }[];
}

export interface Settings {
  phone_region: string;
  graph_physics: boolean;
  avatar_history: boolean;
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
  status: "open" | "on_hold" | "closed";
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
  /** The user responsible for the case ("" for nobody) and their name. */
  assignee_id: string;
  assignee: string;
}

export interface CaseTask {
  id: string;
  case_id: string;
  title: string;
  assignee_id: string;
  assignee: string;
  /** YYYY-MM-DD, or "". */
  due: string;
  done: boolean;
  done_at: string;
  created_by: string;
  created_at: string;
}

/** A user as seen by everyone who can work on cases (no password data). */
export interface UserName {
  id: string;
  username: string;
  role: "admin" | "member";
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

export interface FaceMatch {
  media_id: string;
  person_id: string;
  person_name: string;
  method: "recognition" | "heuristic";
  similarity?: number;
  distance?: number;
  query_face: number;
}

export interface FaceMatchResult {
  query_faces: number;
  matches: FaceMatch[];
  pending: number;
  recognition: boolean;
}

export interface FaceVerify {
  method: "recognition" | "heuristic";
  similarity?: number;
  distance?: number;
}

export interface SiteList {
  id: string;
  name: string;
  url: string;
  homepage: string;
  license: string;
  enabled: boolean;
  downloaded: boolean;
  updated_at?: string;
  sites: number;
  used: number;
  error?: string;
}

export interface SiteListState {
  lists: SiteList[];
  nsfw: boolean;
  protected: boolean;
  maigret_top: number;
  total: number;
  available: boolean;
}

export interface ExternalTool {
  id: string;
  name: string;
  description: string;
  homepage: string;
  install: string;
  inputs: string[];
  available: boolean;
  path?: string;
}

export interface ExternalRun {
  id: string;
  tool: string;
  tool_name: string;
  input: string;
  person_id?: string;
  status: "running" | "done" | "failed" | "canceled";
  started_at: string;
  finished_at?: string;
  exit_code: number;
  error?: string;
  output?: string;
  accounts: Account[];
  items: Item[];
  links: { title: string; url: string }[];
  data?: unknown;
  actor: string;
  saved: boolean;
}

export interface DocField {
  key: string;
  label: string;
  value: string;
}

export interface DocumentResult {
  size: number;
  mime: string;
  meta: { format: string; fields: DocField[]; people: string[]; software: string[] };
  image?: { width?: number; height?: number; gps?: { latitude: number; longitude: number } };
}

export interface CodeHit {
  source: string;
  title: string;
  url: string;
  repo?: string;
  path?: string;
  snippet?: string;
  date?: string;
}

export interface CodeSearchResult {
  query: string;
  hits: CodeHit[];
  totals: Record<string, number>;
  errors: Record<string, string>;
  skipped: Record<string, string>;
}

export interface SocialAccount {
  handle: string;
  name?: string;
  url: string;
  avatar?: string;
}

export interface SocialResult {
  graph: {
    network: string;
    account: SocialAccount;
    followers_count: number;
    following_count: number;
    followers: SocialAccount[];
    following: SocialAccount[];
    mutuals: SocialAccount[];
    truncated: boolean;
  };
  known: { handle: string; person_id: string; person_name: string; account_id: string; relation: "mutual" | "follower" | "following" }[];
}

export interface SunPos {
  time: string;
  azimuth: number;
  elevation: number;
  shadow_azimuth: number;
  shadow_ratio: number;
}

export interface SunResult {
  time_zone: string;
  day: { positions: SunPos[]; sunrise?: string; sunset?: string; noon: SunPos; matches: (SunPos & { error: number })[] };
  at?: SunPos;
}

export interface Visit {
  id: string;
  person_id: string;
  person_name: string;
  case_id: string;
  url: string;
  reason: string;
  requested_by: string;
  status: "pending" | "done" | "dismissed";
  evidence_id: string;
  created_at: string;
  done_at: string;
}
