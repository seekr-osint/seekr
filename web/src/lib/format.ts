const dateFmt = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });
const dateTimeFmt = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });

function parse(v: string | number | undefined | null): Date | null {
  if (v === undefined || v === null || v === "") return null;
  const d = new Date(v);
  return isNaN(d.getTime()) ? null : d;
}

export function formatDate(v?: string | number | null): string {
  const d = parse(v);
  return d ? dateFmt.format(d) : "";
}

export function formatDateTime(v?: string | number | null): string {
  const d = parse(v);
  return d ? dateTimeFmt.format(d) : "";
}

export function relativeTime(v?: string | null): string {
  const d = parse(v);
  if (!d) return "";
  const s = (Date.now() - d.getTime()) / 1000;
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  if (s < 86400 * 30) return `${Math.floor(s / 86400)} d ago`;
  return formatDate(v);
}

const monthFmt = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", timeZone: "UTC" });
const dayFmt = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric", timeZone: "UTC" });

/** The first and last day a partial date (YYYY, YYYY-MM, YYYY-MM-DD) covers. */
function dateBounds(v: string): [Date, Date] | null {
  const m = /^(\d{4})(?:-(\d{2})(?:-(\d{2}))?)?$/.exec(v.trim());
  if (!m) return null;
  const y = +m[1];
  if (!m[2]) return [new Date(Date.UTC(y, 0, 1)), new Date(Date.UTC(y, 11, 31))];
  const mo = +m[2] - 1;
  if (!m[3]) return [new Date(Date.UTC(y, mo, 1)), new Date(Date.UTC(y, mo + 1, 0))];
  const d = new Date(Date.UTC(y, mo, +m[3]));
  return [d, d];
}

function formatPartial(v: string): string {
  const b = dateBounds(v);
  if (!b) return v;
  const len = v.trim().length;
  return len === 4 ? v.trim() : len === 7 ? monthFmt.format(b[0]) : dayFmt.format(b[0]);
}

function ageOn(birth: Date, now: Date): number {
  let age = now.getUTCFullYear() - birth.getUTCFullYear();
  const m = now.getUTCMonth() - birth.getUTCMonth();
  if (m < 0 || (m === 0 && now.getUTCDate() < birth.getUTCDate())) age--;
  return age;
}

/**
 * Formats a birthday that may be partial ("1990", "1990-05") or a range
 * ("1988/1991"), with the possible age: "1988 – 1991 (age 34–38)".
 */
export function formatBirthday(v: string): string {
  if (!v) return "";
  const parts = v.split("/");
  const bounds = parts.map(dateBounds);
  if (parts.length > 2 || bounds.some((b) => !b)) return v;
  const text = parts.map(formatPartial).join(" – ");
  const now = new Date();
  const oldest = ageOn(bounds[0]![0], now);
  const youngest = ageOn(bounds[bounds.length - 1]![1], now);
  if (oldest < 0 || oldest >= 150) return text;
  const age = youngest === oldest ? `${oldest}` : `${Math.max(youngest, 0)}–${oldest}`;
  return `${text} (age ${age})`;
}

/** Formats account field values; unix timestamps become dates. */
export function formatField(key: string, value: unknown): string {
  const s = String(value);
  if (/_unix_ms$/.test(key) && /^\d+$/.test(s)) return formatDate(Number(s));
  if (/_unix$/.test(key) && /^\d+(\.\d+)?$/.test(s)) return formatDate(Number(s) * 1000);
  if (/^(created|updated|joined|registration)$/.test(key) && parse(s)) return formatDate(s);
  return s;
}

export function fieldLabel(key: string): string {
  const k = key.replace(/_unix(_ms)?$/, "").replace(/_/g, " ");
  return k.charAt(0).toUpperCase() + k.slice(1);
}

export function bytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(0)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}
