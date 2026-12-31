import { useEffect, useState, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import { Ban, Check, Play, Upload } from "lucide-react";
import { api, enc, errorMessage } from "../../lib/api";
import type { ExternalRun, ExternalTool as Tool, PersonSummary } from "../../lib/types";
import { relativeTime } from "../../lib/format";
import { Alert, Badge, Button, Card, CopyButton, Empty, ExtLink, Field, Loading, useToast } from "../../components/ui";
import { ToolPage } from "../../components/tool";

export function useExternalTools() {
  return useQuery({ queryKey: ["external-tools"], queryFn: () => api.get<Tool[]>("/external"), staleTime: 60_000 });
}

function usePeople() {
  return useQuery({ queryKey: ["people", "", "", ""], queryFn: () => api.get<PersonSummary[]>("/people?q=&kind=&tag=") });
}

const statusTone = (s: ExternalRun["status"]) => (s === "done" ? "success" : s === "failed" ? "danger" : s === "running" ? "accent" : undefined);

export default function ExternalToolPage() {
  const [params, setParams] = useSearchParams();
  const tools = useExternalTools();
  const people = usePeople();
  const toolId = params.get("tool") || "";
  const [input, setInput] = useState(params.get("input") || "");
  const [person, setPerson] = useState(params.get("person") || "");
  const [file, setFile] = useState<File | null>(null);
  const [runId, setRunId] = useState(params.get("run") || "");
  const qc = useQueryClient();
  const toast = useToast();

  const runs = useQuery({
    queryKey: ["external-runs"],
    queryFn: () => api.get<ExternalRun[]>("/external/runs"),
    refetchInterval: (q) => (q.state.data?.some((r) => r.status === "running") ? 2000 : false),
  });
  const tool = tools.data?.find((t) => t.id === toolId) ?? tools.data?.find((t) => t.available) ?? tools.data?.[0];
  const isFile = tool?.inputs[0] === "file";

  useEffect(() => {
    if (tool && tool.id !== toolId) setParams((p) => ({ ...Object.fromEntries(p), tool: tool.id }), { replace: true });
  }, [tool, toolId, setParams]);

  const start = useMutation({
    mutationFn: () => {
      if (isFile) {
        const fd = new FormData();
        if (file) fd.append("file", file);
        if (person) fd.append("person_id", person);
        return api.post<ExternalRun>(`/external/${enc(tool!.id)}/run`, fd);
      }
      return api.post<ExternalRun>(`/external/${enc(tool!.id)}/run`, { input: input.trim(), person_id: person });
    },
    onSuccess: (r) => {
      setRunId(r.id);
      qc.invalidateQueries({ queryKey: ["external-runs"] });
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    start.mutate();
  };

  return (
    <ToolPage
      title="External tools"
      description={
        <>
          Run well-known OSINT tools installed on the machine running seekr and save what they find. seekr starts them without a shell, with the case's proxy, and only
          finds programs in <code>PATH</code>, <code>~/.local/bin</code>, <code>~/go/bin</code> or <code>SEEKR_TOOL_PATH</code>.
        </>
      }
    >
      {tools.isLoading ? (
        <Loading />
      ) : tools.isError ? (
        <Alert tone="danger">{errorMessage(tools.error)}</Alert>
      ) : (
        <div className="grid-2" style={{ alignItems: "start" }}>
          <Card title="Tools" bodyless>
            <div className="list">
              {tools.data!.map((t) => (
                <button
                  key={t.id}
                  type="button"
                  className="list-item"
                  style={{ textAlign: "left", width: "100%", border: 0, borderBottom: "1px solid var(--border)", cursor: "pointer", font: "inherit", color: "inherit", background: t.id === tool?.id ? "var(--surface-hover)" : "transparent" }}
                  onClick={() => setParams({ tool: t.id })}
                >
                  <div className="grow">
                    <div className="row">
                      <strong>{t.name}</strong>
                      {t.available ? <Badge tone="success">installed</Badge> : <Badge>not installed</Badge>}
                      <span className="faint small">{t.inputs.join(", ")}</span>
                    </div>
                    <div className="small muted">{t.description}</div>
                  </div>
                </button>
              ))}
            </div>
          </Card>
          {tool && (
            <Card title={tool.name} actions={<ExtLink href={tool.homepage}>Project</ExtLink>}>
              <div className="stack">
                {!tool.available && (
                  <Alert tone="warning">
                    {tool.name} is not installed on the machine running seekr. Install it, then reload this page:
                    <div className="row" style={{ marginTop: 6 }}>
                      <code>{tool.install}</code>
                      <CopyButton text={tool.install} />
                    </div>
                  </Alert>
                )}
                {tool.available && tool.path && <div className="small faint">Uses {tool.path}</div>}
                <form className="stack-sm" onSubmit={submit}>
                  {isFile ? (
                    <Field label="File">
                      <label className="btn" style={{ alignSelf: "start" }}>
                        <Upload size={16} />
                        {file ? file.name : "Choose file…"}
                        <input type="file" hidden onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
                      </label>
                    </Field>
                  ) : (
                    <Field label={tool.inputs.length === 1 ? capitalize(tool.inputs[0]) : `Input (${tool.inputs.join(", ")})`}>
                      <input className="input" value={input} onChange={(e) => setInput(e.target.value)} spellCheck={false} autoCapitalize="off" placeholder={placeholder(tool.inputs[0])} />
                    </Field>
                  )}
                  <Field label="Person" hint="Optional. The run uses the person's case proxy, and findings can be saved to them.">
                    <select className="select" value={person} onChange={(e) => setPerson(e.target.value)}>
                      <option value="">None</option>
                      {people.data?.map((p) => (
                        <option key={p.id} value={p.id}>
                          {p.name}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <div>
                    <Button type="submit" variant="primary" icon={<Play />} loading={start.isPending} disabled={!tool.available || (isFile ? !file : !input.trim())}>
                      Run {tool.name}
                    </Button>
                  </div>
                </form>
              </div>
            </Card>
          )}
        </div>
      )}

      {runId && <RunDetail id={runId} defaultPerson={person} />}

      <Card title="Recent runs" bodyless>
        {runs.data?.length ? (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Tool</th>
                  <th>Input</th>
                  <th>Status</th>
                  <th style={{ textAlign: "right" }}>Found</th>
                  <th>Started</th>
                </tr>
              </thead>
              <tbody>
                {runs.data.map((r) => (
                  <tr key={r.id} onClick={() => setRunId(r.id)} style={{ cursor: "pointer", background: r.id === runId ? "var(--surface-hover)" : undefined }}>
                    <td>{r.tool_name}</td>
                    <td className="mono">{r.input}</td>
                    <td>
                      <Badge tone={statusTone(r.status)}>{r.status}</Badge> {r.saved && <Badge tone="success">saved</Badge>}
                    </td>
                    <td style={{ textAlign: "right" }}>
                      {r.accounts.length + r.items.length}
                    </td>
                    <td className="muted nowrap">{relativeTime(r.started_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <Empty title="No runs yet">Runs are kept in memory until seekr restarts. Save findings to a person to keep them.</Empty>
        )}
      </Card>
    </ToolPage>
  );
}

function RunDetail({ id, defaultPerson }: { id: string; defaultPerson: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({
    queryKey: ["external-run", id],
    queryFn: () => api.get<ExternalRun>(`/external/runs/${enc(id)}`),
    refetchInterval: (q) => (q.state.data?.status === "running" ? 1500 : false),
  });
  const people = usePeople();
  const [person, setPerson] = useState("");
  const [accSel, setAccSel] = useState<Set<number> | null>(null);
  const [itemSel, setItemSel] = useState<Set<number> | null>(null);
  const r = q.data;
  useEffect(() => {
    if (r?.status === "running") return;
    qc.invalidateQueries({ queryKey: ["external-runs"] });
  }, [r?.status, qc]);
  useEffect(() => {
    setAccSel(null);
    setItemSel(null);
    setPerson("");
  }, [id]);
  const cancel = useMutation({ mutationFn: () => api.del(`/external/runs/${enc(id)}`), onSuccess: () => q.refetch() });
  const save = useMutation({
    mutationFn: () =>
      api.post<{ accounts: number; items: number }>(`/external/runs/${enc(id)}/save`, {
        person_id: person || r?.person_id || defaultPerson,
        accounts: [...(accSel ?? allIdx(r?.accounts.length ?? 0))],
        items: [...(itemSel ?? allIdx(r?.items.length ?? 0))],
      }),
    onSuccess: (d) => {
      const pid = person || r?.person_id || defaultPerson;
      qc.invalidateQueries({ queryKey: ["person", pid] });
      qc.invalidateQueries({ queryKey: ["external-runs"] });
      q.refetch();
      toast(`Saved ${d.accounts} accounts (to review) and ${d.items} identifiers (as suggestions)`);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  if (q.isLoading) return <Loading />;
  if (q.isError || !r) return <Alert tone="danger">{errorMessage(q.error)}</Alert>;
  const accs = accSel ?? allIdx(r.accounts.length);
  const items = itemSel ?? allIdx(r.items.length);
  const toggle = (set: Set<number>, i: number, apply: (s: Set<number>) => void) => {
    const n = new Set(set);
    if (n.has(i)) n.delete(i);
    else n.add(i);
    apply(n);
  };
  const target = person || r.person_id || defaultPerson;
  const found = r.accounts.length + r.items.length;
  return (
    <Card
      title={
        <span className="row">
          {r.tool_name} · <span className="mono">{r.input}</span> <Badge tone={statusTone(r.status)}>{r.status}</Badge>
        </span>
      }
      actions={
        r.status === "running" ? (
          <Button size="sm" icon={<Ban />} loading={cancel.isPending} onClick={() => cancel.mutate()}>
            Cancel
          </Button>
        ) : undefined
      }
    >
      <div className="stack">
        {r.status === "running" && <Loading label={`Running since ${relativeTime(r.started_at)}`} />}
        {r.error && <Alert tone="danger">{r.error}</Alert>}
        {r.status !== "running" && found === 0 && !r.error && <p className="muted">The tool finished without findings seekr could read. Its output is below.</p>}
        {r.accounts.length > 0 && (
          <div className="stack-sm">
            <h3>Accounts ({r.accounts.length})</h3>
            <div className="table-wrap card">
              <table className="table">
                <tbody>
                  {r.accounts.map((a, i) => (
                    <tr key={i}>
                      <td style={{ width: 30 }}>
                        <input type="checkbox" checked={accs.has(i)} onChange={() => toggle(accs, i, setAccSel)} aria-label={`Select ${a.service}`} />
                      </td>
                      <td>{a.service}</td>
                      <td>{a.url ? <ExtLink href={a.url}>{a.username || a.url}</ExtLink> : a.username}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        )}
        {r.items.length > 0 && (
          <div className="stack-sm">
            <h3>Identifiers ({r.items.length})</h3>
            <div className="table-wrap card">
              <table className="table">
                <tbody>
                  {r.items.map((it, i) => (
                    <tr key={i}>
                      <td style={{ width: 30 }}>
                        <input type="checkbox" checked={items.has(i)} onChange={() => toggle(items, i, setItemSel)} aria-label={`Select ${it.value}`} />
                      </td>
                      <td className="muted">{it.kind}</td>
                      <td className="mono">{it.value}</td>
                      <td className="small faint">{it.label}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </div>
        )}
        {found > 0 && r.status === "done" && (
          <div className="row wrap">
            <select className="select" style={{ maxWidth: 260 }} value={target} onChange={(e) => setPerson(e.target.value)} aria-label="Person to save to">
              <option value="">Choose person…</option>
              {people.data?.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <Button variant="primary" icon={<Check />} disabled={!target || accs.size + items.size === 0} loading={save.isPending} onClick={() => save.mutate()}>
              Save {accs.size + items.size} selected
            </Button>
            {r.saved && <span className="small muted">Already saved once; saving again skips duplicates.</span>}
          </div>
        )}
        {r.links.length > 0 && (
          <div className="stack-sm">
            <h3>Links</h3>
            <ul className="small" style={{ margin: 0, paddingLeft: 18 }}>
              {r.links.map((l, i) => (
                <li key={i}>
                  <ExtLink href={l.url}>{l.title || l.url}</ExtLink>
                </li>
              ))}
            </ul>
          </div>
        )}
        {r.output && (
          <details>
            <summary className="small muted" style={{ cursor: "pointer" }}>
              Tool output
            </summary>
            <pre className="code-block" style={{ maxHeight: 400, overflow: "auto", whiteSpace: "pre-wrap" }}>
              {r.output}
            </pre>
          </details>
        )}
        {r.data !== undefined && r.data !== null && (
          <details>
            <summary className="small muted" style={{ cursor: "pointer" }}>
              Parsed data
            </summary>
            <pre className="code-block" style={{ maxHeight: 400, overflow: "auto" }}>
              {JSON.stringify(r.data, null, 2)}
            </pre>
          </details>
        )}
      </div>
    </Card>
  );
}

const allIdx = (n: number) => new Set(Array.from({ length: n }, (_, i) => i));
const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
const placeholder = (kind: string) =>
  ({ username: "johndoe", email: "jane@example.com", phone: "+14155550123", domain: "example.com", ip: "203.0.113.7" })[kind] ?? "";
