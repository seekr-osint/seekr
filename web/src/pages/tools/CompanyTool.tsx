import { useState } from "react";
import { Link } from "react-router-dom";
import { enc } from "../../lib/api";
import { Alert, Badge, Empty, ExtLink } from "../../components/ui";
import { ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

interface Company {
  name: string;
  jurisdiction: string;
  number: string;
  status: string;
  address: string;
  founded?: string;
  source: string;
  url: string;
}

export default function CompanyTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const q = useLookup<{ companies: Company[]; errors: Record<string, string> }>("company", input, (v) => `/tools/company?q=${enc(v)}`);
  return (
    <ToolPage
      title="Company search"
      description={
        <>
          Legal entities from GLEIF (worldwide LEI register, no key needed) and OpenCorporates (with a token from <Link to="/settings?tab=integrations">Settings</Link>).
        </>
      }
    >
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="Company name or registration number" button="Search" loading={q.isFetching} />
      <ToolResult q={q}>
        {(r) => (
          <div className="stack-sm">
            {Object.entries(r.errors ?? {}).map(([k, v]) => (
              <Alert key={k} tone="warning">
                {k}: {v}
              </Alert>
            ))}
            <div className="card">
              {r.companies.length === 0 ? (
                <Empty title="No companies found" />
              ) : (
                <div className="table-wrap">
                  <table className="table">
                    <thead>
                      <tr>
                        <th>Name</th>
                        <th>Jurisdiction</th>
                        <th>Number</th>
                        <th>Status</th>
                        <th>Source</th>
                      </tr>
                    </thead>
                    <tbody>
                      {r.companies.map((c, i) => (
                        <tr key={i}>
                          <td>
                            <strong>{c.url ? <ExtLink href={c.url}>{c.name}</ExtLink> : c.name}</strong>
                            {c.address && <div className="small muted">{c.address}</div>}
                          </td>
                          <td>{c.jurisdiction}</td>
                          <td className="mono small">{c.number}</td>
                          <td>
                            {c.status && <Badge tone={/active|issued/i.test(c.status) ? "success" : undefined}>{c.status}</Badge>}
                            {c.founded && <div className="small faint">since {c.founded}</div>}
                          </td>
                          <td className="muted">{c.source}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
            <p className="small muted">To track a company, add it under Organizations and link people to it.</p>
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
