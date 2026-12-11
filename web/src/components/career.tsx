import { useState } from "react";
import { ExternalLink, Home, MapPin } from "lucide-react";
import type { Item } from "../lib/types";
import { Avatar, Badge } from "./ui";

/** Structured fields of occupation and education items (stored in item.data). */
export interface CareerFields {
  title?: string;
  organization?: string;
  employment_type?: string;
  field?: string;
  location?: string;
  description?: string;
  url?: string;
}

export const CAREER_KINDS = new Set(["occupation", "education"]);

export function careerFields(it: Pick<Item, "data">): CareerFields {
  const d = it.data ?? {};
  const s = (k: keyof CareerFields) => (typeof d[k] === "string" ? (d[k] as string) : undefined);
  return {
    title: s("title"),
    organization: s("organization"),
    employment_type: s("employment_type"),
    field: s("field"),
    location: s("location"),
    description: s("description"),
    url: s("url"),
  };
}

/** The one-line value of a career item, as the server builds it. */
export function careerValue(kind: string, f: CareerFields): string {
  const title = f.title?.trim() ?? "";
  const org = f.organization?.trim() ?? "";
  if (title && org) return kind === "education" ? `${title}, ${org}` : `${title} at ${org}`;
  return title || org;
}

interface YM {
  y: number;
  m?: number; // 1–12
}

function parseYM(v?: string): YM | null {
  const m = /^(\d{4})(?:-(\d{2}))?(?:-\d{2})?$/.exec((v ?? "").trim());
  if (!m) return null;
  return { y: Number(m[1]), m: m[2] ? Number(m[2]) : undefined };
}

const monthFmt = new Intl.DateTimeFormat(undefined, { month: "short", year: "numeric" });

export function formatYM(v?: string): string {
  const d = parseYM(v);
  if (!d) return v ?? "";
  return d.m ? monthFmt.format(new Date(d.y, d.m - 1, 1)) : String(d.y);
}

function nowYM(): YM {
  const n = new Date();
  return { y: n.getFullYear(), m: n.getMonth() + 1 };
}

/** Length of a period in months, counting both ends like LinkedIn does; null when unknown. */
function months(start?: string, end?: string): number | null {
  const s = parseYM(start);
  const e = end ? parseYM(end) : nowYM();
  if (!s || !e) return null;
  if (s.m && e.m) return Math.max(1, (e.y - s.y) * 12 + (e.m - s.m) + 1);
  return Math.max(0, e.y - s.y) * 12 || null;
}

function formatMonths(n: number | null, exact: boolean): string {
  if (!n) return "";
  const y = Math.floor(n / 12);
  const m = n % 12;
  const parts = [y ? `${y} yr${y > 1 ? "s" : ""}` : "", exact && m ? `${m} mo${m > 1 ? "s" : ""}` : ""].filter(Boolean);
  return parts.join(" ");
}

function period(it: Item): string {
  if (!it.start_date && !it.end_date) return "";
  const range = `${it.start_date ? formatYM(it.start_date) : "?"} – ${it.end_date ? formatYM(it.end_date) : "Present"}`;
  const exact = !!parseYM(it.start_date)?.m && (!it.end_date || !!parseYM(it.end_date)?.m);
  const dur = formatMonths(months(it.start_date, it.end_date), exact);
  return dur ? `${range} · ${dur}` : range;
}

/** Sort key: current positions first, then by end date, then by start date, newest first. */
function sortKey(it: Item): string {
  // "2019" and "2019-10" pad to the same shape, so a year-only date sorts
  // at the start of its year.
  const norm = (d: string) => (d.length === 4 ? `${d}-00-00` : d.length === 7 ? `${d}-00` : d);
  const end = it.end_date ? it.end_date : it.start_date ? "9999-99-99" : "";
  return `${norm(end)}|${norm(it.start_date || "")}`;
}

const sameOrg = (a?: string, b?: string) => !!a && !!b && a.trim().toLowerCase() === b.trim().toLowerCase();

interface Group {
  org?: string;
  items: Item[];
}

/** Consecutive positions at the same organization are grouped, like on LinkedIn. */
function groupItems(items: Item[]): Group[] {
  const sorted = [...items].sort((a, b) => sortKey(b).localeCompare(sortKey(a)));
  const groups: Group[] = [];
  for (const it of sorted) {
    const org = careerFields(it).organization;
    const last = groups[groups.length - 1];
    if (last && sameOrg(last.org, org)) last.items.push(it);
    else groups.push({ org, items: [it] });
  }
  return groups;
}

/** A LinkedIn-style list of positions or degrees. */
export function CareerTimeline({ items, kind, onSelect }: { items: Item[]; kind: "occupation" | "education"; onSelect?: (it: Item) => void }) {
  return (
    <div className="career">
      {groupItems(items).map((g, i) =>
        g.items.length > 1 ? (
          <div key={i} className="career-entry">
            <Avatar name={g.org ?? "?"} square />
            <div className="grow">
              <div className="career-title">{g.org}</div>
              <div className="small muted">{groupDuration(g.items)}</div>
              <div className="career-roles">
                {g.items.map((it) => (
                  <div key={it.id} className="career-role">
                    <Role item={it} kind={kind} nested onSelect={onSelect} />
                  </div>
                ))}
              </div>
            </div>
          </div>
        ) : (
          <div key={i} className="career-entry">
            <Avatar name={g.org ?? careerFields(g.items[0]).title ?? (g.items[0].value.length > 60 ? "?" : g.items[0].value)} square />
            <div className="grow">
              <Role item={g.items[0]} kind={kind} onSelect={onSelect} />
            </div>
          </div>
        ),
      )}
    </div>
  );
}

function groupDuration(items: Item[]): string {
  const starts = items.map((i) => i.start_date).filter(Boolean).sort();
  const ongoing = items.some((i) => i.start_date && !i.end_date);
  const ends = items.map((i) => i.end_date).filter(Boolean).sort();
  if (!starts.length) return "";
  const end = ongoing ? undefined : ends[ends.length - 1];
  const exact = !!parseYM(starts[0])?.m && (!end || !!parseYM(end)?.m);
  return formatMonths(months(starts[0], end), exact);
}

function Role({ item, kind, nested, onSelect }: { item: Item; kind: string; nested?: boolean; onSelect?: (it: Item) => void }) {
  const f = careerFields(item);
  const structured = !!(f.title || f.organization);
  // Older entries may hold a whole career as one text; show it as text.
  const combined = !structured && item.value.length > 120;
  const title = structured ? f.title || f.organization : combined ? "Combined entry (not split into positions)" : item.value;
  const sub = [nested ? "" : f.title ? f.organization : "", kind === "education" ? f.field : f.employment_type].filter(Boolean).join(" · ");
  const when = period(item);
  return (
    <div className="stack-sm" style={{ gap: 2 }}>
      <div className="row wrap" style={{ gap: 6 }}>
        {onSelect ? (
          <button className="career-title linklike" onClick={() => onSelect(item)} title="Edit">
            {title}
          </button>
        ) : (
          <span className="career-title">{title}</span>
        )}
        {item.status === "suggested" && <Badge tone="warning">suggested</Badge>}
        {item.confidence > 0 && item.confidence < 100 && (
          <Badge tone={item.confidence < 50 ? "warning" : undefined} title="Confidence">
            {item.confidence}%
          </Badge>
        )}
        {f.url && (
          <a className="faint" href={f.url} target="_blank" rel="noopener noreferrer nofollow" title={`Source: ${f.url}`}>
            <ExternalLink size={13} />
          </a>
        )}
      </div>
      {sub && <div className="small">{sub}</div>}
      {when && <div className="small muted">{when}</div>}
      {f.location && <div className="small muted">{f.location}</div>}
      <Clamp text={structured ? (f.description ?? "") : combined ? item.value : ""} />
    </div>
  );
}

function Clamp({ text }: { text: string }) {
  const [open, setOpen] = useState(false);
  if (!text) return null;
  return (
    <div className="small career-desc">
      <span className={open ? undefined : "clamp-3"}>{text}</span>
      {text.length > 200 && (
        <button className="linklike small muted" onClick={() => setOpen(!open)}>
          {open ? "show less" : "show more"}
        </button>
      )}
    </div>
  );
}

export const PLACE_KINDS = new Set(["address", "location"]);

/**
 * Where the person lives now: the newest address (else frequented place)
 * without an end date. Confirmed entries win over suggestions.
 */
export function currentPlace(items: Item[]): Item | undefined {
  const open = items.filter((i) => PLACE_KINDS.has(i.kind) && !i.end_date);
  const rank = (i: Item) => `${i.status === "confirmed" ? 1 : 0}${i.kind === "address" ? 1 : 0}${i.start_date.padEnd(10, "0")}`;
  return open.sort((a, b) => rank(b).localeCompare(rank(a)))[0];
}

/** Addresses and frequented places, newest first, with their periods. */
export function PlacesTimeline({ items, onSelect }: { items: Item[]; onSelect?: (it: Item) => void }) {
  const sorted = [...items].sort((a, b) => sortKey(b).localeCompare(sortKey(a)));
  return (
    <div className="career">
      {sorted.map((it) => {
        const when = period(it);
        const map = `https://www.openstreetmap.org/search?query=${encodeURIComponent(it.value)}`;
        const url = careerFields(it).url;
        return (
          <div key={it.id} className="career-entry">
            <span className="avatar square place-icon">{it.kind === "address" ? <Home size={18} /> : <MapPin size={18} />}</span>
            <div className="grow stack-sm" style={{ gap: 2 }}>
              <div className="row wrap" style={{ gap: 6 }}>
                {onSelect ? (
                  <button className="career-title linklike" onClick={() => onSelect(it)} title="Edit">
                    {it.value}
                  </button>
                ) : (
                  <span className="career-title">{it.value}</span>
                )}
                {it.status === "suggested" && <Badge tone="warning">suggested</Badge>}
                {it.confidence > 0 && it.confidence < 100 && (
                  <Badge tone={it.confidence < 50 ? "warning" : undefined} title="Confidence">
                    {it.confidence}%
                  </Badge>
                )}
              </div>
              <div className="small">
                {it.kind === "address" ? "Address" : "Frequented place"}
                {it.label && it.label.length <= 40 ? ` · ${it.label}` : ""}
              </div>
              {when && <div className="small muted">{when}</div>}
              {it.label && it.label.length > 40 && <div className="small career-desc">{it.label}</div>}
              <div className="row small" style={{ gap: 10 }}>
                <a className="muted" href={map} target="_blank" rel="noopener noreferrer nofollow">
                  Map
                </a>
                {url && (
                  <a className="muted" href={url} target="_blank" rel="noopener noreferrer nofollow">
                    Source
                  </a>
                )}
              </div>
            </div>
          </div>
        );
      })}
    </div>
  );
}
