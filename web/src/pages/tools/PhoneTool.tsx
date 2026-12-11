import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, enc } from "../../lib/api";
import type { PhoneResult, Settings } from "../../lib/types";
import { PhoneResultView } from "../../components/results";
import { RegionSelect } from "../../components/RegionSelect";
import { SaveToPerson, saveItem, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

export default function PhoneTool() {
  const settings = useQuery({ queryKey: ["settings"], queryFn: () => api.get<Settings>("/settings") });
  const [value, setValue] = useState("");
  const [region, setRegion] = useState<string | null>(null);
  const [input, setInput] = useState("");
  const reg = region ?? settings.data?.phone_region ?? "";
  const q = useLookup<PhoneResult>("phone", input ? input + "|" + reg : "", () => `/tools/phone/${enc(input)}?region=${enc(reg)}`);
  return (
    <ToolPage title="Phone lookup" description="Country, region, original carrier, line type and time zone, worked out offline from the number itself. Plus links to messengers and lookup sites.">
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="+49 30 1234567" inputMode="tel" loading={q.isFetching}>
        <RegionSelect value={reg} onChange={setRegion} emptyLabel="Country for local numbers…" style={{ width: 240 }} />
      </ToolForm>
      <p className="small muted" style={{ marginTop: -6 }}>
        Best: the full international number with <strong>+</strong> and country code, e.g. <code>+49 30 1234567</code> or <code>0049 30 1234567</code>. Spaces, dashes and
        brackets are fine. For a local number without country code (e.g. <code>030 1234567</code>), choose the country it belongs to. The default country is set
        under Settings → General.
      </p>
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
