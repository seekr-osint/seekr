import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { api, enc } from "../../lib/api";
import type { ScanResult } from "../../lib/types";
import { ScanResultsView } from "../../components/results";
import { SaveToPerson, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";
import { EpicLookupLink } from "../../components/epic";
import { SourcePicker } from "../../components/sources";

export default function UsernameTool() {
  const [params] = useSearchParams();
  const [value, setValue] = useState(params.get("q") ?? "");
  const [input, setInput] = useState(params.get("q") ?? "");
  const [sources, setSources] = useState<string[]>([]);
  const [runSources, setRunSources] = useState<string[]>([]);
  const q = useLookup<ScanResult[]>(`username:${runSources.join(",")}`, input, (v) => `/tools/username/${enc(v.replace(/^@/, ""))}${runSources.length ? `?sources=${runSources.join(",")}` : ""}`);
  return (
    <ToolPage title="Username scan" description="Checks a username on every supported service, including your custom ones.">
      <ToolForm
        value={value}
        onChange={setValue}
        onSubmit={(v) => {
          setRunSources(sources);
          setInput(v);
        }}
        placeholder="username"
        button="Scan"
        loading={q.isFetching}
      />
      <SourcePicker value={sources} onChange={setSources} />
      {value.trim() && (
        <div>
          <EpicLookupLink username={value} />
        </div>
      )}
      <ToolResult q={q}>
        {(results) => (
          <div className="stack-sm">
            {results.some((r) => r.status === "found") && (
              <div>
                <SaveToPerson
                  label="Save found accounts to person"
                  suggestedName={results.find((r) => r.display_name)?.display_name ?? input}
                  save={async (pid) => {
                    // The person scan stores every found account for review and remembers the username.
                    await api.post(`/people/${enc(pid)}/scan`, { username: input, services: results.filter((r) => r.status === "found").map((r) => r.service) });
                  }}
                />
              </div>
            )}
            <ScanResultsView results={results} />
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
