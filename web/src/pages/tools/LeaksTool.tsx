import { useState } from "react";
import { Link } from "react-router-dom";
import { enc } from "../../lib/api";
import { Alert, Badge, Empty, ExtLink } from "../../components/ui";
import { ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

interface Result {
  query: string;
  hibp?: { Name: string; Title: string; Domain: string; BreachDate: string; DataClasses: string[]; IsVerified: boolean }[];
  intelx?: { name: string; date: string; bucket: string; media: string; url: string }[];
  errors: Record<string, string>;
}

export default function LeaksTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const q = useLookup<Result>("leaks", input, (v) => `/tools/leaks?q=${enc(v)}`);
  return (
    <ToolPage
      title="Breaches & leaks"
      description={
        <>
          Searches Have I Been Pwned (email addresses) and Intelligence X (emails, domains, IPs, URLs, phone numbers). Both need an API key in{" "}
          <Link to="/settings?tab=integrations">Settings</Link>.
        </>
      }
    >
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="Email, domain, IP …" button="Search" loading={q.isFetching} />
      <ToolResult q={q}>
        {(r) => (
          <div className="stack">
            {Object.entries(r.errors ?? {}).map(([k, v]) => (
              <Alert key={k} tone="warning">
                {k === "hibp" ? "Have I Been Pwned" : "Intelligence X"}: {v}
              </Alert>
            ))}
            {r.hibp && (
              <div className="card">
                <div className="card-header">
                  <h3>Have I Been Pwned ({r.hibp.length})</h3>
                </div>
                {r.hibp.length === 0 ? (
                  <Empty title="Not in any known breach" />
                ) : (
                  <div className="list">
                    {r.hibp.map((b) => (
                      <div key={b.Name} className="list-item" style={{ alignItems: "flex-start" }}>
                        <div className="grow">
                          <strong>{b.Title}</strong> <span className="muted small">{b.Domain}</span> {!b.IsVerified && <Badge>unverified</Badge>}
                          <div className="small muted">{b.DataClasses.join(", ")}</div>
                        </div>
                        <span className="small muted nowrap">{b.BreachDate}</span>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}
            {r.intelx && (
              <div className="card">
                <div className="card-header">
                  <h3>Intelligence X ({r.intelx.length})</h3>
                </div>
                {r.intelx.length === 0 ? (
                  <Empty title="No records" />
                ) : (
                  <div className="list">
                    {r.intelx.map((x, i) => (
                      <div key={i} className="list-item">
                        <div className="grow" style={{ minWidth: 0 }}>
                          <div className="truncate">{x.url ? <ExtLink href={x.url}>{x.name || "record"}</ExtLink> : x.name}</div>
                          <div className="small muted">
                            {x.bucket} {x.media && `· ${x.media}`}
                          </div>
                        </div>
                        <span className="small muted nowrap">{x.date?.slice(0, 10)}</span>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
