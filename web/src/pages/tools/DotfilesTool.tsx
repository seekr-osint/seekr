import { useState } from "react";
import { Link } from "react-router-dom";
import { api, enc } from "../../lib/api";
import { Alert, Badge, Card, Empty, ExtLink } from "../../components/ui";
import { SaveToPerson, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

interface Finding {
  repo: string;
  path: string;
  url: string;
  rule: string;
  severity: "high" | "medium" | "low";
  line: number;
  match: string;
  value: string;
}

interface Result {
  username: string;
  repos: string[];
  repos_scanned: number;
  files_scanned: number;
  findings: Finding[];
  counts: Record<string, number>;
  rate_remaining?: string;
  errors?: string[];
}

const SEVERITY_TONE: Record<string, "danger" | "warning" | "accent"> = {
  high: "danger",
  medium: "warning",
  low: "accent",
};

// noteLine turns a finding into a single-line note, including the raw value
// (the committed secret or address), trimmed to the note length limit.
function noteLine(f: Finding): string {
  const prefix = `${f.severity.toUpperCase()} · ${f.rule} — ${f.repo}/${f.path}:${f.line} — `;
  const room = 300 - prefix.length;
  const val = f.value.length > room ? f.value.slice(0, Math.max(0, room - 1)) + "…" : f.value;
  return prefix + val;
}

export default function DotfilesTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const q = useLookup<Result>("github-dotfiles", input, (v) => `/tools/github/${enc(v)}/dotfiles`);
  return (
    <ToolPage
      title="GitHub dotfiles scan"
      description={
        <>
          Finds a user's public dotfiles repositories and scans the files for secrets and personal data committed by mistake:
          private keys, API tokens, cloud credentials and email addresses. Set a GitHub token in <Link to="/settings">Settings</Link> for
          higher rate limits.
        </>
      }
    >
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="GitHub username" button="Scan" loading={q.isFetching} />
      <ToolResult q={q}>
        {(r) => (
          <div className="stack">
            <div className="row wrap">
              <Badge tone={r.counts.high ? "danger" : undefined}>High: {r.counts.high ?? 0}</Badge>
              <Badge tone={r.counts.medium ? "warning" : undefined}>Medium: {r.counts.medium ?? 0}</Badge>
              <Badge tone={r.counts.low ? "accent" : undefined}>Low: {r.counts.low ?? 0}</Badge>
              <span className="muted small">
                {r.repos_scanned} dotfiles {r.repos_scanned === 1 ? "repo" : "repos"} · {r.files_scanned} files scanned
                {r.rate_remaining && ` · ${r.rate_remaining} API requests left`}
              </span>
            </div>

            {r.repos.length > 0 && (
              <span className="muted small break">
                Repositories: {r.repos.join(", ")}
              </span>
            )}
            {r.rate_remaining === "0" && <Alert tone="warning">GitHub's rate limit is used up; results may be incomplete.</Alert>}
            {r.errors?.map((e, i) => (
              <Alert key={i} tone="warning">
                {e}
              </Alert>
            ))}

            {r.repos.length === 0 ? (
              <Empty title="No dotfiles repositories found">
                {r.username} has no public repository that looks like a dotfiles collection.
              </Empty>
            ) : r.findings.length === 0 ? (
              <Empty title="Nothing risky found">
                Scanned {r.files_scanned} files in {r.repos.length} {r.repos.length === 1 ? "repository" : "repositories"} and found no
                committed secrets or personal data.
              </Empty>
            ) : (
              r.findings.map((f, i) => (
                <Card
                  key={i}
                  title={
                    <span className="row">
                      <Badge tone={SEVERITY_TONE[f.severity]}>{f.severity}</Badge>
                      <span>{f.rule}</span>
                      <ExtLink href={f.url}>
                        {f.repo}/{f.path}:{f.line}
                      </ExtLink>
                    </span>
                  }
                >
                  <pre className="code-block">{f.match}</pre>
                </Card>
              ))
            )}

            {r.findings.length > 0 && (
              <div>
                <SaveToPerson
                  label="Save findings to notes"
                  suggestedName={r.username}
                  save={async (pid) => {
                    for (const f of r.findings) {
                      await api.post(`/people/${enc(pid)}/notes`, { text: noteLine(f), source_url: f.url });
                    }
                  }}
                />
                <p className="muted small" style={{ marginTop: "0.5rem" }}>
                  Saves one note per finding, including the full value found (not the redacted preview above).
                </p>
              </div>
            )}
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
