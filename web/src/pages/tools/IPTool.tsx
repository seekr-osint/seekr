import { useState } from "react";
import { enc } from "../../lib/api";
import type { IPResult } from "../../lib/types";
import { IPResultView } from "../../components/results";
import { SaveToPerson, saveItem, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

export default function IPTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const q = useLookup<IPResult>("ip", input, (v) => `/tools/ip/${enc(v)}`);
  return (
    <ToolPage title="IP lookup" description="Approximate location, network owner (RDAP) and reverse DNS of an IPv4 or IPv6 address.">
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="203.0.113.7" loading={q.isFetching} />
      <ToolResult q={q}>
        {(r) => (
          <div className="stack">
            <div>
              <SaveToPerson save={saveItem("ip", r.ip, "IP lookup", { lookup: r, looked_up_at: new Date().toISOString() })} />
            </div>
            <IPResultView r={r} />
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
