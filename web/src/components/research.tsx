import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, Check, Clock, Copy, Play, RotateCw, Square, X } from "lucide-react";
import { Link } from "react-router-dom";
import { api, enc, errorMessage } from "../lib/api";
import { formatDateTime, relativeTime } from "../lib/format";
import { Alert, Badge, Button, copyText, Dialog, Field, Loading, Segmented, useToast } from "./ui";

interface AIStatus {
  configured: boolean;
  model: string;
  host: string;
  max_steps: number;
  run_token_limit: number;
  tokens: { used: number; limit: number; period: string; resets: string };
}

interface AgentEvent {
  at: string;
  type: "tool" | "message" | "error" | "info";
  tool?: string;
  args?: string;
  text?: string;
  ok?: boolean;
}

interface AgentRun {
  id: string;
  person_id: string;
  prompt: string;
  focus: string;
  model: string;
  status: "running" | "done" | "failed" | "stopped" | "interrupted";
  started_by: string;
  steps: number;
  tokens_in: number;
  tokens_out: number;
  summary: string;
  error: string;
  log: AgentEvent[];
  created_at: string;
  finished_at: string;
  resumable: boolean;
}

const PROMPTS = [
  { id: "research_person", label: "Research online" },
  { id: "find_contradictions", label: "Find contradictions" },
] as const;

const STATUS_TONE: Record<AgentRun["status"], "accent" | "success" | "danger" | "warning" | undefined> = {
  running: "accent",
  done: "success",
  failed: "danger",
  stopped: "warning",
  interrupted: "warning",
};

/** Research a person with AI: with seekr's built-in agent, or with an AI client over MCP. */
export function ResearchDialog({ personId, onClose }: { personId: string; onClose: () => void }) {
  const status = useQuery({ queryKey: ["ai-status"], queryFn: () => api.get<AIStatus>("/ai/status") });
  const [mode, setMode] = useState<"seekr" | "mcp" | null>(null);
  const current = mode ?? (status.data ? (status.data.configured ? "seekr" : "mcp") : null);
  return (
    <Dialog title="Research with AI" wide onClose={onClose} footer={<Button onClick={onClose}>Close</Button>}>
      <div className="stack">
        <Segmented
          options={[
            { id: "seekr", label: "Run in seekr" },
            { id: "mcp", label: "AI client (MCP)" },
          ]}
          value={current ?? "seekr"}
          onChange={setMode}
        />
        {!current && <Loading />}
        {current === "seekr" && status.data && <AgentPanel personId={personId} status={status.data} onClose={onClose} />}
        {current === "mcp" && <MCPPanel personId={personId} onClose={onClose} />}
      </div>
    </Dialog>
  );
}

function AgentPanel({ personId, status, onClose }: { personId: string; status: AIStatus; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [prompt, setPrompt] = useState<(typeof PROMPTS)[number]["id"]>("research_person");
  const [focus, setFocus] = useState("");
  const [open, setOpen] = useState<string | null>(null);
  const runs = useQuery({
    queryKey: ["ai-runs", personId],
    queryFn: () => api.get<AgentRun[]>(`/people/${enc(personId)}/ai-runs`),
    refetchInterval: (q) => (q.state.data?.some((r) => r.status === "running") ? 2000 : false),
  });
  const running = runs.data?.find((r) => r.status === "running");
  // Refresh the person when a run finishes, so its suggestions show up.
  const wasRunning = useRef<string | null>(null);
  useEffect(() => {
    if (running) wasRunning.current = running.id;
    else if (wasRunning.current) {
      wasRunning.current = null;
      qc.invalidateQueries({ queryKey: ["person", personId] });
      qc.invalidateQueries({ queryKey: ["ai-log", personId] });
    }
  }, [running, personId, qc]);
  const start = useMutation({
    mutationFn: () => api.post<AgentRun>(`/people/${enc(personId)}/ai-runs`, { prompt, focus }),
    onSuccess: (r) => {
      setOpen(r.id);
      runs.refetch();
    },
    onError: (e) => toast(errorMessage(e), true),
  });

  if (!status.configured) {
    return (
      <Alert>
        No model is set up yet. An admin can add any OpenAI-compatible API (base URL, key and model) under{" "}
        <Link to="/settings?tab=access" onClick={onClose}>
          Settings → Access & AI → Built-in AI agent
        </Link>
        . Or use an AI client over MCP instead.
      </Alert>
    );
  }
  const shown = runs.data?.find((r) => r.id === open) ?? running ?? runs.data?.[0];
  return (
    <div className="stack">
      <p className="muted small">
        seekr runs the research itself with <strong>{status.model}</strong>
        {status.host && <> on {status.host}</>}, using the same tools as MCP clients. Everything it adds is a <strong>suggestion</strong> for you to review; it stops after{" "}
        {status.max_steps} tool calls{status.run_token_limit > 0 && <> or {status.run_token_limit.toLocaleString()} tokens</>}. You can close this window: the run continues, waits out a busy model API (429, "at capacity") and retries by itself, and a run that still fails can be resumed.
      </p>
      {status.tokens.limit > 0 && (
        <p className="muted small">
          {status.tokens.used.toLocaleString()} of {status.tokens.limit.toLocaleString()} tokens used this {status.tokens.period}, resets {formatDateTime(status.tokens.resets)}.
        </p>
      )}
      <div className="row wrap" style={{ alignItems: "flex-end" }}>
        <Field label="Task">
          <Segmented options={PROMPTS.map((p) => ({ id: p.id, label: p.label }))} value={prompt} onChange={setPrompt} />
        </Field>
        {prompt === "research_person" && (
          <Field label="Focus (optional)">
            <input className="input" style={{ minWidth: 260 }} value={focus} onChange={(e) => setFocus(e.target.value)} placeholder="e.g. current employer, accounts on Reddit" />
          </Field>
        )}
        <Button variant="primary" icon={<Play />} loading={start.isPending} disabled={!!running} onClick={() => start.mutate()} title={running ? "A run is going" : undefined}>
          Start
        </Button>
      </div>
      {runs.isLoading && <Loading />}
      {shown && <RunView run={shown} otherRunning={!!running && running.id !== shown.id} />}
      {runs.data && runs.data.length > 1 && (
        <div className="stack-sm">
          <span className="muted small">Earlier runs</span>
          <div className="row wrap">
            {runs.data
              .filter((r) => r.id !== shown?.id)
              .map((r) => (
                <button key={r.id} className="chip" onClick={() => setOpen(r.id)} title={formatDateTime(r.created_at)}>
                  {relativeTime(r.created_at)} · {r.status} · {r.steps} steps
                </button>
              ))}
          </div>
        </div>
      )}
    </div>
  );
}

function RunView({ run, otherRunning }: { run: AgentRun; otherRunning: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const stop = useMutation({
    mutationFn: () => api.post(`/ai-runs/${enc(run.id)}/stop`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["ai-runs", run.person_id] }),
    onError: (e) => toast(errorMessage(e), true),
  });
  const resume = useMutation({
    mutationFn: () => api.post(`/ai-runs/${enc(run.id)}/resume`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["ai-runs", run.person_id] }),
    onError: (e) => toast(errorMessage(e), true),
  });
  const last = run.log[run.log.length - 1];
  // The model API was busy and seekr is waiting before trying again.
  const waiting = run.status === "running" && last?.type === "info" && last.text?.includes("Trying again");
  const logRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (run.status === "running" && logRef.current) logRef.current.scrollTop = logRef.current.scrollHeight;
  }, [run.log.length, run.status]);
  const tokens = run.tokens_in + run.tokens_out;
  return (
    <div className="card">
      <div className="card-header">
        <div className="row wrap" style={{ gap: 8 }}>
          <Bot size={16} />
          <Badge tone={waiting ? "warning" : STATUS_TONE[run.status]}>{waiting ? "waiting for the model API" : run.status === "running" ? "running…" : run.status}</Badge>
          <span className="small muted">
            {PROMPTS.find((p) => p.id === run.prompt)?.label ?? run.prompt}
            {run.focus && ` · focus: ${run.focus}`} · {run.model} · {run.steps} tool calls
            {tokens > 0 && ` · ${tokens.toLocaleString()} tokens`} · started {relativeTime(run.created_at)}
            {run.started_by && ` by ${run.started_by}`}
          </span>
        </div>
        {run.status === "running" && (
          <Button size="sm" variant="danger" icon={<Square />} loading={stop.isPending} onClick={() => stop.mutate()}>
            Stop
          </Button>
        )}
        {run.resumable && (
          <Button
            size="sm"
            variant="primary"
            icon={<RotateCw />}
            loading={resume.isPending}
            disabled={otherRunning}
            title={otherRunning ? "Another run for this person is going" : "Continue where the run stopped"}
            onClick={() => resume.mutate()}
          >
            Resume
          </Button>
        )}
      </div>
      <div ref={logRef} className="agent-log">
        {run.log.length === 0 && run.status === "running" && <Loading label="Waiting for the model" />}
        {run.log.map((ev, i) => (
          <div key={i} className={`agent-ev ${ev.type}`}>
            {ev.type === "tool" ? (
              <>
                <span className={ev.ok ? "agent-ok" : "agent-fail"}>{ev.ok ? <Check size={13} /> : <X size={13} />}</span>
                <div className="grow">
                  <code>{ev.tool}</code> <span className="faint small break">{ev.args}</span>
                  {ev.text && <div className="small muted agent-text">{stripWrapper(ev.text)}</div>}
                </div>
              </>
            ) : ev.type === "info" ? (
              <>
                <span className="faint">
                  <Clock size={13} />
                </span>
                <div className="small muted grow">{ev.text}</div>
              </>
            ) : (
              <div className={ev.type === "error" ? "small agent-error" : "small"}>{ev.text}</div>
            )}
          </div>
        ))}
        {run.status === "running" && run.log.length > 0 && !waiting && <Loading label="Working" />}
      </div>
      {run.error && <Alert tone="danger">{run.error}</Alert>}
      {run.summary && (
        <div className="card-body">
          <h3>Summary</h3>
          <div className="pre small">{run.summary}</div>
        </div>
      )}
    </div>
  );
}

/** Drops the untrusted-data preamble from a tool result preview. */
function stripWrapper(t: string) {
  return t.replace(/^The following is data[^\n]*\n/, "").replace(/^<untrusted-data[^>]*>\s*/, "").replace(/\s+/g, " ");
}

/** Shows the research_person prompt for an AI client connected over MCP. */
function MCPPanel({ personId, onClose }: { personId: string; onClose: () => void }) {
  const toast = useToast();
  const q = useQuery({
    queryKey: ["mcp-prompt", "research_person", personId],
    queryFn: () => api.get<{ text: string }>(`/mcp/prompts/research_person?person_id=${enc(personId)}`),
  });
  const copy = (text: string) => copyText(text).then(() => toast("Copied"), (e) => toast(errorMessage(e), true));
  return (
    <div className="stack">
      <p className="muted small">
        An AI client connected to seekr over MCP (Claude Desktop, Claude Code and others) can read this person's report, search the web and social media, read pages and
        add what it finds as <strong>suggestions</strong> for you to review. Connect it under{" "}
        <Link to="/settings?tab=access" onClick={onClose}>
          Settings → Access & AI
        </Link>{" "}
        with a token that can write, then pick the <code>research_person</code> prompt in the client or paste the text below.
      </p>
      <p className="muted small">
        X, Instagram, Facebook, LinkedIn and similar sites show little without a login. An admin can save a login for them under{" "}
        <Link to="/settings?tab=access" onClick={onClose}>
          Settings → Site logins
        </Link>
        ; the AI then reads those pages as that account, without ever seeing its cookies. Every lookup is rate limited and written to the audit log.
      </p>
      {q.isLoading && <Loading />}
      {q.error && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
      {q.data && (
        <>
          <pre className="code-block">{q.data.text}</pre>
          <div>
            <Button icon={<Copy />} onClick={() => copy(q.data.text)}>
              Copy prompt
            </Button>
          </div>
        </>
      )}
    </div>
  );
}
