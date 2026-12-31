import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";

interface Region {
  code: string;
  calling_code: number;
}

const names = typeof Intl !== "undefined" && "DisplayNames" in Intl ? new Intl.DisplayNames(undefined, { type: "region" }) : null;

/** Picks the country used for phone numbers written without +country code. */
export function RegionSelect({ value, onChange, emptyLabel = "No default country", style }: { value: string; onChange: (v: string) => void; emptyLabel?: string; style?: React.CSSProperties }) {
  const q = useQuery({ queryKey: ["phone-regions"], queryFn: () => api.get<Region[]>("/tools/phone-regions"), staleTime: Infinity });
  const options = useMemo(
    () =>
      (q.data ?? [])
        .map((r) => ({ ...r, name: names?.of(r.code) ?? r.code }))
        .sort((a, b) => a.name.localeCompare(b.name)),
    [q.data],
  );
  return (
    <select className="select" value={value} onChange={(e) => onChange(e.target.value)} style={style} aria-label="Country for local numbers">
      <option value="">{emptyLabel}</option>
      {options.map((r) => (
        <option key={r.code} value={r.code}>
          {r.name} (+{r.calling_code})
        </option>
      ))}
    </select>
  );
}
