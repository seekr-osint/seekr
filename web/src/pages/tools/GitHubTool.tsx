import { useState } from "react";
import { Link } from "react-router-dom";
import { enc } from "../../lib/api";
import { Alert, Badge, CopyButton, Empty, ExtLink } from "../../components/ui";
import { SaveToPerson, saveItem, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

interface Result {
  username: string;
  repos_scanned: number;
  rate_remaining?: string;
  emails: { email: string; names: string[]; commits: number; repos: string[]; example_url: string; noreply: boolean }[];
}

export default function GitHubTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const q = useLookup<Result>("github", input, (v) => `/tools/github/${enc(v)}/emails`);
  return (
    <ToolPage
      title="GitHub commit emails"
      description={
        <>
          Collects the author addresses in a user's public commits. Set a GitHub token in <Link to="/settings">Settings</Link> for higher rate limits.
        </>
      }
    >
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="GitHub username" button="Search" loading={q.isFetching} />
      <ToolResult q={q}>
        {(r) => (
          <div className="stack-sm">
            <span className="muted small">
              {r.repos_scanned} repositories scanned
              {r.rate_remaining && ` · ${r.rate_remaining} API requests left`}
            </span>
            {r.rate_remaining === "0" && <Alert tone="warning">GitHub's rate limit is used up; results may be incomplete.</Alert>}
            {r.emails.length === 0 ? (
              <div className="card">
                <Empty title="No addresses found" />
              </div>
            ) : (
              <div className="card table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>Email</th>
                      <th>Author names</th>
                      <th style={{ textAlign: "right" }}>Commits</th>
                      <th>Repositories</th>
                      <th />
                    </tr>
                  </thead>
                  <tbody>
                    {r.emails.map((e) => (
                      <tr key={e.email}>
                        <td>
                          <code className="break">{e.email}</code> {e.noreply && <Badge>noreply</Badge>}
                        </td>
                        <td className="muted">{e.names.join(", ")}</td>
                        <td style={{ textAlign: "right" }}>{e.commits}</td>
                        <td className="small muted break">{e.repos.slice(0, 4).join(", ")}{e.repos.length > 4 && ` +${e.repos.length - 4}`}</td>
                        <td className="actions nowrap">
                          <CopyButton text={e.email} />
                          {e.example_url && <ExtLink href={e.example_url}>commit</ExtLink>}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {r.emails.some((e) => !e.noreply) && (
              <div>
                <SaveToPerson
                  label="Save addresses to person"
                  suggestedName={r.emails[0]?.names[0] ?? r.username}
                  save={async (pid) => {
                    for (const e of r.emails.filter((x) => !x.noreply)) await saveItem("email", e.email, `GitHub commits of ${r.username}`)(pid);
                  }}
                />
              </div>
            )}
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
