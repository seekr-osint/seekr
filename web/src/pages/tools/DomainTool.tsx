import { useState } from "react";
import { enc } from "../../lib/api";
import type { DomainResult } from "../../lib/types";
import { DomainResultView } from "../../components/results";
import { SaveToPerson, saveItem, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";
import { Button, CopyButton } from "../../components/ui";

export default function DomainTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const [whois, setWhois] = useState(false);
  const q = useLookup<DomainResult>("domain", input, (v) => `/tools/domain/${enc(v)}`);
  const w = useLookup<{ raw: string }>("whois", whois ? input : "", (v) => `/tools/whois/${enc(v)}`);
  return (
    <ToolPage title="Domain & WHOIS" description="DNS records, registration data (RDAP), subdomains from certificate transparency, and raw WHOIS.">
      <ToolForm
        value={value}
        onChange={setValue}
        onSubmit={(v) => {
          setWhois(false);
          setInput(v);
        }}
        placeholder="example.com or https://example.com/page"
        loading={q.isFetching}
      />
      <ToolResult q={q}>
        {(r) => (
          <div className="stack">
            <div className="row">
              <SaveToPerson save={saveItem("domain", r.domain, "domain lookup", { lookup: r, looked_up_at: new Date().toISOString() })} />
              {!whois && <Button onClick={() => setWhois(true)}>Show raw WHOIS</Button>}
            </div>
            <DomainResultView r={r} />
            {whois && (
              <div className="stack-sm">
                <div className="row">
                  <h3>WHOIS</h3>
                  <span className="spacer" />
                  {w.data && <CopyButton text={w.data.raw} label="Copy" />}
                </div>
                <ToolResult q={w}>{(d) => <div className="code-block" style={{ maxHeight: 400 }}>{d.raw}</div>}</ToolResult>
              </div>
            )}
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
