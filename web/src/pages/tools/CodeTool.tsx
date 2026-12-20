import { useState } from "react";
import { enc } from "../../lib/api";
import type { CodeSearchResult } from "../../lib/types";
import { Alert, Badge, Card, Empty, ExtLink } from "../../components/ui";
import { ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

const SOURCES: Record<string, string> = { github: "GitHub code", "grep.app": "grep.app", psbdmp: "Pastebin (psbdmp)" };

export default function CodeTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const q = useLookup<CodeSearchResult>("code", input, (v) => `/tools/code?q=${enc(v)}`);
  return (
    <ToolPage
      title="Code & paste search"
      description="Finds an email, username, domain or phone number in public source code (GitHub, grep.app) and in Pastebin dumps. People leak addresses in commits, config files and dumps."
    >
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="jane@example.com" button="Search" loading={q.isFetching} />
      <ToolResult q={q}>
        {(r) => (
          <div className="stack">
            <div className="row wrap">
              {Object.keys(SOURCES).map((s) =>
                r.skipped?.[s] ? (
                  <Badge key={s} title={r.skipped[s]}>
                    {SOURCES[s]}: skipped
                  </Badge>
                ) : r.errors[s] ? (
                  <Badge key={s} tone="warning" title={r.errors[s]}>
                    {SOURCES[s]}: failed
                  </Badge>
                ) : (
                  <Badge key={s} tone={r.totals[s] ? "accent" : undefined}>
                    {SOURCES[s]}: {r.totals[s] ?? 0}
                  </Badge>
                ),
              )}
            </div>
            {Object.entries(r.skipped ?? {}).map(([s, e]) => (
              <Alert key={s}>
                {SOURCES[s] ?? s} skipped: {e}
              </Alert>
            ))}
            {Object.entries(r.errors).map(([s, e]) => (
              <Alert key={s} tone="warning">
                {SOURCES[s] ?? s} failed: {e}
              </Alert>
            ))}
            {r.hits.length === 0 && Object.keys(r.totals).length === 0 ? (
              <Empty title="No source could be searched">Fix the problems above or try again later.</Empty>
            ) : r.hits.length === 0 ? (
              <Empty title="Nothing found">
                No public file or paste mentions “{r.query}” in the sources that answered ({Object.keys(r.totals).map((s) => SOURCES[s] ?? s).join(", ")}).
              </Empty>
            ) : (
              r.hits.map((h, i) => (
                <Card
                  key={i}
                  title={
                    <span className="row">
                      <Badge>{SOURCES[h.source] ?? h.source}</Badge>
                      <ExtLink href={h.url}>{h.title}</ExtLink>
                      {h.date && <span className="faint small">{h.date}</span>}
                    </span>
                  }
                >
                  {h.snippet ? <pre className="code-block">{h.snippet}</pre> : <span className="muted small">No preview</span>}
                </Card>
              ))
            )}
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
