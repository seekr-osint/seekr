import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { api } from "../lib/api";
import type { SiteListState } from "../lib/types";

export function useSiteLists() {
  return useQuery({ queryKey: ["sitelists"], queryFn: () => api.get<SiteListState>("/services/lists"), staleTime: 60_000 });
}

/** The site lists enabled for scans, with how many sites each adds. */
export function useScanSources() {
  const q = useSiteLists();
  const lists = (q.data?.lists ?? []).filter((l) => l.enabled && l.downloaded && l.used > 0);
  const builtin = (q.data?.total ?? 0) - lists.reduce((n, l) => n + l.used, 0);
  return { lists, builtin };
}

/**
 * Chooses which sources a username scan uses. Renders nothing unless a
 * site list is enabled. `value` empty means all sources.
 */
export function SourcePicker({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  const { lists, builtin } = useScanSources();
  if (lists.length === 0) return null;
  const all = ["builtin", ...lists.map((l) => l.id)];
  const selected = value.length ? value : all;
  const toggle = (id: string) => {
    const next = selected.includes(id) ? selected.filter((x) => x !== id) : [...selected, id];
    onChange(next.length === all.length || next.length === 0 ? [] : next);
  };
  const count = (id: string) => (id === "builtin" ? builtin : lists.find((l) => l.id === id)?.used ?? 0);
  const total = selected.reduce((n, id) => n + count(id), 0);
  return (
    <div className="row wrap small" style={{ gap: 10 }}>
      <span className="muted">Sites:</span>
      {all.map((id) => (
        <label key={id} className="row" style={{ gap: 4 }}>
          <input type="checkbox" checked={selected.includes(id)} onChange={() => toggle(id)} />
          {id === "builtin" ? "seekr" : lists.find((l) => l.id === id)?.name} <span className="faint">({count(id)})</span>
        </label>
      ))}
      <span className="faint">
        {total} sites{total > 400 && " · large scans take a few minutes"} · <Link to="/settings?tab=services">manage</Link>
      </span>
    </div>
  );
}
