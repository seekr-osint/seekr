import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { enc } from "../../lib/api";
import type { EmailResult } from "../../lib/types";
import { EmailResultView } from "../../components/results";
import { SaveToPerson, saveItem, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

export default function EmailTool() {
  const [params] = useSearchParams();
  const [value, setValue] = useState(params.get("q") ?? "");
  const [input, setInput] = useState(params.get("q") ?? "");
  const q = useLookup<EmailResult>("email", input, (v) => `/tools/email/${enc(v)}`);
  return (
    <ToolPage
      title="Email lookup"
      description="Mail server, Gravatar, PGP keys, GitHub commits, accounts on a few services and known data breaches. Nothing is sent to the address."
    >
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="name@example.com" inputMode="email" loading={q.isFetching} />
      <ToolResult q={q}>
        {(r) => (
          <div className="stack">
            <div>
              <SaveToPerson suggestedName={r.gravatar?.display_name ?? ""} save={saveItem("email", r.email, "email lookup", { lookup: r, looked_up_at: new Date().toISOString() })} />
            </div>
            <EmailResultView r={r} />
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
