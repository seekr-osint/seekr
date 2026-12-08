import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, enc } from "../../lib/api";
import type { PhoneResult, Settings } from "../../lib/types";
import { PhoneResultView } from "../../components/results";
import { SaveToPerson, saveItem, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

export default function PhoneTool() {
  const settings = useQuery({ queryKey: ["settings"], queryFn: () => api.get<Settings>("/settings") });
  const [value, setValue] = useState("");
  const [region, setRegion] = useState<string | null>(null);
  const [input, setInput] = useState("");
  const reg = region ?? settings.data?.phone_region ?? "";
  const q = useLookup<PhoneResult>("phone", input ? input + "|" + reg : "", () => `/tools/phone/${enc(input)}?region=${enc(reg)}`);
  return (
    <ToolPage title="Phone lookup" description="Country, region, original carrier, line type and time zone, computed offline. Plus links to messengers and lookup sites.">
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="+1 202 555 0143" inputMode="tel" loading={q.isFetching}>
        <input className="input" style={{ width: 90 }} maxLength={2} placeholder="Region" title="Region for numbers without +country code" value={reg} onChange={(e) => setRegion(e.target.value.toUpperCase())} />
      </ToolForm>
      {input && (
        <ToolResult q={q}>
          {(r) => (
            <div className="stack">
              {r.valid && (
                <div>
                  <SaveToPerson save={saveItem("phone", r.e164 || r.input, "phone lookup", { lookup: r, looked_up_at: new Date().toISOString() })} />
                </div>
              )}
              <PhoneResultView r={r} />
            </div>
          )}
        </ToolResult>
      )}
    </ToolPage>
  );
}
