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

export function ageFrom(birthday: string): number | null {
  const d = parse(birthday);
  if (!d || !/^\d{4}-\d{2}-\d{2}/.test(birthday)) return null;
  const now = new Date();
  let age = now.getFullYear() - d.getFullYear();
  const m = now.getMonth() - d.getMonth();
  if (m < 0 || (m === 0 && now.getDate() < d.getDate())) age--;
  return age >= 0 && age < 150 ? age : null;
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
