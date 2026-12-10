import { useMemo, useState } from "react";
import { enc } from "../../lib/api";
import { Button, CopyButton, Empty, ExtLink, Field } from "../../components/ui";
import { ToolPage, ToolResult, useLookup } from "../../components/tool";

interface Hit {
  title: string;
  url: string;
  snippet: string;
  engine?: string;
}

interface Dork {
  exact: string;
  any: string;
  site: string;
  inurl: string;
  intitle: string;
  filetype: string;
  exclude: string;
  after: string;
}

const EMPTY: Dork = { exact: "", any: "", site: "", inurl: "", intitle: "", filetype: "", exclude: "", after: "" };

function build(d: Dork, base: string) {
  const parts: string[] = [];
  if (base.trim()) parts.push(base.trim());
  if (d.exact.trim()) parts.push(`"${d.exact.trim().replace(/"/g, "")}"`);
  const any = d.any.split(",").map((s) => s.trim()).filter(Boolean);
  if (any.length) parts.push(any.length > 1 ? `(${any.map((a) => (a.includes(" ") ? `"${a}"` : a)).join(" OR ")})` : any[0]);
  const sites = d.site.split(",").map((s) => s.trim()).filter(Boolean);
  if (sites.length) parts.push(sites.length > 1 ? `(${sites.map((s) => `site:${s}`).join(" OR ")})` : `site:${sites[0]}`);
  if (d.inurl.trim()) parts.push(`inurl:${d.inurl.trim()}`);
  if (d.intitle.trim()) parts.push(`intitle:"${d.intitle.trim()}"`);
  if (d.filetype.trim()) parts.push(`filetype:${d.filetype.trim().replace(/^\./, "")}`);
  d.exclude.split(",").map((s) => s.trim()).filter(Boolean).forEach((x) => parts.push(`-${x.includes(" ") ? `"${x}"` : x}`));
  if (d.after.trim()) parts.push(`after:${d.after.trim()}`);
  return parts.join(" ");
}

const ENGINES = [
  { name: "Google", url: (q: string) => `https://www.google.com/search?q=${enc(q)}` },
  { name: "Bing", url: (q: string) => `https://www.bing.com/search?q=${enc(q)}` },
  { name: "DuckDuckGo", url: (q: string) => `https://duckduckgo.com/?q=${enc(q)}` },
  { name: "Yandex", url: (q: string) => `https://yandex.com/search/?text=${enc(q)}` },
  { name: "Brave", url: (q: string) => `https://search.brave.com/search?q=${enc(q)}` },
  { name: "Mojeek", url: (q: string) => `https://www.mojeek.com/search?q=${enc(q)}` },
];

const PRESETS: { label: string; apply: (d: Dork) => Dork }[] = [
  { label: "Social profiles", apply: (d) => ({ ...d, site: "instagram.com, facebook.com, x.com, linkedin.com, tiktok.com" }) },
  { label: "Documents", apply: (d) => ({ ...d, filetype: "pdf" }) },
  { label: "Pastes", apply: (d) => ({ ...d, site: "pastebin.com, ghostbin.site, rentry.co" }) },
  { label: "Code", apply: (d) => ({ ...d, site: "github.com, gitlab.com" }) },
  { label: "CVs", apply: (d) => ({ ...d, any: "cv, resume, lebenslauf", filetype: "pdf" }) },
];

export default function SearchTool() {
  const [base, setBase] = useState("");
  const [d, setD] = useState<Dork>(EMPTY);
  const [input, setInput] = useState("");
  const query = useMemo(() => build(d, base), [d, base]);
  const q = useLookup<Hit[]>("search", input, (v) => `/tools/search?q=${enc(v)}`);
  const set = (k: keyof Dork) => (e: React.ChangeEvent<HTMLInputElement>) => setD({ ...d, [k]: e.target.value });

  return (
    <ToolPage title="Search & dorks" description="Build a query with search operators, then open it in a search engine or run it here (DuckDuckGo, falling back to Google, Bing, Brave and Mojeek if an engine is blocked).">
      <div className="card card-body stack">
        <Field label="Search terms">
          <input className="input" value={base} onChange={(e) => setBase(e.target.value)} placeholder="Words to look for" autoFocus />
        </Field>
        <div className="form-grid">
          <Field label="Exact phrase">
            <input className="input" value={d.exact} onChange={set("exact")} placeholder="Jane Doe" />
          </Field>
          <Field label="Any of (comma separated)">
            <input className="input" value={d.any} onChange={set("any")} placeholder="janedoe, jdoe" />
          </Field>
          <Field label="Only on sites">
            <input className="input" value={d.site} onChange={set("site")} placeholder="reddit.com, github.com" />
          </Field>
          <Field label="In URL">
            <input className="input" value={d.inurl} onChange={set("inurl")} />
          </Field>
          <Field label="In title">
            <input className="input" value={d.intitle} onChange={set("intitle")} />
          </Field>
          <Field label="File type">
            <input className="input" value={d.filetype} onChange={set("filetype")} placeholder="pdf, docx, xlsx" />
          </Field>
          <Field label="Exclude">
            <input className="input" value={d.exclude} onChange={set("exclude")} placeholder="words, to, skip" />
          </Field>
          <Field label="After date" hint="Google only">
            <input className="input" value={d.after} onChange={set("after")} placeholder="2022-01-01" />
          </Field>
        </div>
        <div className="row wrap">
          <span className="muted small">Presets:</span>
          {PRESETS.map((p) => (
            <button key={p.label} className="chip" onClick={() => setD(p.apply(d))}>
              {p.label}
            </button>
          ))}
          <button className="chip" onClick={() => { setD(EMPTY); setBase(""); }}>
            Clear
          </button>
        </div>
        <div className="row">
          <code className="code-block" style={{ flex: 1, margin: 0, padding: "8px 10px" }}>{query || <span className="faint">Your query appears here</span>}</code>
          {query && <CopyButton text={query} />}
        </div>
        <div className="row wrap">
          <Button variant="primary" disabled={!query} loading={q.isFetching} onClick={() => setInput(query)}>
            Search here
          </Button>
          {ENGINES.map((e) =>
            query ? (
              <a key={e.name} className="btn" href={e.url(query)} target="_blank" rel="noopener noreferrer nofollow">
                {e.name}
              </a>
            ) : (
              <button key={e.name} className="btn" disabled>
                {e.name}
              </button>
            ),
          )}
        </div>
      </div>
      <ToolResult q={q}>
        {(hits) =>
          hits.length === 0 ? (
            <div className="card">
              <Empty title="No results">No engine found anything. Some engines support fewer operators than Google; try opening the query in Google.</Empty>
            </div>
          ) : (
            <div className="card">
              {hits[0]?.engine && <div className="list-item faint small">Results from {hits[0].engine}</div>}
              {hits.map((h) => (
                <div key={h.url} className="list-item" style={{ alignItems: "flex-start" }}>
                  <div className="grow stack-sm" style={{ gap: 2 }}>
                    <ExtLink href={h.url}>
                      <strong>{h.title}</strong>
                    </ExtLink>
                    <span className="faint small break">{h.url}</span>
                    {h.snippet && <span className="small muted">{h.snippet}</span>}
                  </div>
                </div>
              ))}
            </div>
          )
        }
      </ToolResult>
    </ToolPage>
  );
}
