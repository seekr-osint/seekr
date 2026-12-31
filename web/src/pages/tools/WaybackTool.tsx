import { useMemo, useState } from "react";
import { enc } from "../../lib/api";
import { Badge, Empty, ExtLink } from "../../components/ui";
import { ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

interface Result {
  url: string;
  snapshots: { timestamp: string; url: string; original: string; status: string }[];
  save_url: string;
  calendar_url: string;
}

function ts(t: string) {
  return `${t.slice(0, 4)}-${t.slice(4, 6)}-${t.slice(6, 8)} ${t.slice(8, 10)}:${t.slice(10, 12)}`;
}

export default function WaybackTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const q = useLookup<Result>("wayback", input, (v) => `/tools/wayback?url=${enc(v)}`);
  return (
    <ToolPage title="Wayback Machine" description="Archived copies of a page from the Internet Archive, newest first. Useful for deleted profiles and old versions of a site.">
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="https://example.com/profile" button="Find snapshots" loading={q.isFetching} />
      <ToolResult q={q}>{(r) => <Snapshots r={r} />}</ToolResult>
    </ToolPage>
  );
}

function Snapshots({ r }: { r: Result }) {
  const byYear = useMemo(() => {
    const m = new Map<string, Result["snapshots"]>();
    r.snapshots.forEach((s) => {
      const y = s.timestamp.slice(0, 4);
      m.set(y, [...(m.get(y) ?? []), s]);
    });
    return [...m.entries()];
  }, [r]);
  return (
    <div className="stack">
      <div className="row wrap">
        <span className="muted">{r.snapshots.length} snapshots (latest 100 shown)</span>
        <span className="spacer" />
        <a className="btn" href={r.calendar_url} target="_blank" rel="noreferrer">
          Open calendar
        </a>
        <a className="btn" href={r.save_url} target="_blank" rel="noreferrer">
          Archive now
        </a>
      </div>
      {r.snapshots.length === 0 ? (
        <div className="card">
          <Empty title="Not archived">The Internet Archive has no copy of this URL. You can ask it to archive the page now.</Empty>
        </div>
      ) : (
        byYear.map(([year, list]) => (
          <div key={year} className="card">
            <div className="kind-group-title">{year}</div>
            {list.map((s) => (
              <div key={s.timestamp + s.original} className="list-item">
                <span className="nowrap" style={{ width: 140 }}>
                  {ts(s.timestamp)}
                </span>
                <span className="grow small muted truncate">{s.original}</span>
                <Badge tone={s.status.startsWith("2") ? undefined : "warning"}>{s.status || "?"}</Badge>
                <ExtLink href={s.url}>view</ExtLink>
              </div>
            ))}
          </div>
        ))
      )}
    </div>
  );
}
