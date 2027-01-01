import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Download, KeyRound, Lock, Plus, Search, Send, Trash } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { APIToken, AuditEntry, Info, ServiceHealth, Settings as SettingsT, SiteListState } from "../lib/types";
import { useSiteLists } from "../components/sources";
import { formatDateTime, relativeTime } from "../lib/format";
import { Alert, Badge, Button, Card, copyText, Dialog, Empty, ExtLink, Field, Loading, Segmented, useConfirm, useToast } from "../components/ui";

export function useSettings() {
  return useQuery({ queryKey: ["settings"], queryFn: () => api.get<SettingsT>("/settings") });
}

export function useSaveSettings() {
  const qc = useQueryClient();
  const toast = useToast();
  return useMutation({
    mutationFn: (body: Record<string, string | boolean>) => api.put<SettingsT>("/settings", body),
    onSuccess: (d) => {
      qc.setQueryData(["settings"], d);
      toast("Saved");
    },
    onError: (e) => toast(errorMessage(e), true),
  });
}

/** A write-only input for a secret setting: shows whether it is set, never its value. */
function SecretInput({ k, s, placeholder }: { k: string; s: SettingsT; placeholder?: string }) {
  const save = useSaveSettings();
  const [v, setV] = useState("");
  const isSet = Boolean(s[`${k}_set`]);
  return (
    <div className="row">
      <input className="input" type="password" autoComplete="off" placeholder={isSet ? "•••••••• (set)" : placeholder} value={v} onChange={(e) => setV(e.target.value)} />
      <Button disabled={!v} loading={save.isPending && save.variables?.[k] === v} onClick={() => save.mutate({ [k]: v }, { onSuccess: () => setV("") })}>
        Save
      </Button>
      {isSet && (
        <Button variant="ghost" onClick={() => save.mutate({ [k]: "" })}>
          Remove
        </Button>
      )}
    </div>
  );
}

/** A plain text setting with its own save button. */
function TextSetting({ k, s, placeholder, width, type }: { k: string; s: SettingsT; placeholder?: string; width?: number; type?: string }) {
  const save = useSaveSettings();
  const cur = String(s[k] ?? "");
  const [v, setV] = useState(cur);
  useEffect(() => setV(cur), [cur]);
  return (
    <div className="row">
      <input className="input" style={width ? { width } : undefined} type={type} value={v} placeholder={placeholder} onChange={(e) => setV(e.target.value)} />
      <Button disabled={v === cur} onClick={() => save.mutate({ [k]: v })}>
        Save
      </Button>
    </div>
  );
}

function withSettings(title: string, render: (s: SettingsT) => React.ReactNode) {
  return function Section() {
    const q = useSettings();
    if (!q.data) return <Card title={title}>{q.isError ? <Alert tone="danger">{errorMessage(q.error)}</Alert> : <Loading />}</Card>;
    return <Card title={title}>{render(q.data)}</Card>;
  };
}

interface SearchUsage {
  engine: string;
  used: number;
  limit: number;
  period: "day" | "week" | "month";
  resets: string;
}

/** Limit for a paid search API: searches per day, week or month, with this period's usage. */
function SearchLimit({ prefix, engine, s, unit = "Searches", width = 90 }: { prefix: string; engine: string; s: SettingsT; unit?: string; width?: number }) {
  const save = useSaveSettings();
  const usage = useQuery({ queryKey: ["search-usage"], queryFn: () => api.get<SearchUsage[]>("/search/usage"), refetchInterval: 60_000 });
  const curLimit = String(s[`${prefix}_limit`] ?? "");
  const curPeriod = String(s[`${prefix}_period`] || "month");
  const [limit, setLimit] = useState(curLimit);
  const [period, setPeriod] = useState(curPeriod);
  useEffect(() => setLimit(curLimit), [curLimit]);
  useEffect(() => setPeriod(curPeriod), [curPeriod]);
  const u = usage.data?.find((x) => x.engine === engine);
  const qc = useQueryClient();
  return (
    <div className="stack-sm">
      <div className="row wrap">
        <input
          className="input"
          style={{ width, flex: "none" }}
          type="number"
          min={0}
          placeholder="No limit"
          aria-label={unit}
          value={limit}
          onChange={(e) => setLimit(e.target.value)}
        />
        <select className="select" style={{ width: "auto", flex: "none" }} aria-label="Period" value={period} onChange={(e) => setPeriod(e.target.value)}>
          <option value="day">per day</option>
          <option value="week">per week</option>
          <option value="month">per month</option>
        </select>
        <Button
          disabled={limit === curLimit && period === curPeriod}
          onClick={() => save.mutate({ [`${prefix}_limit`]: limit, [`${prefix}_period`]: period }, { onSuccess: () => qc.invalidateQueries({ queryKey: ["search-usage"] }) })}
        >
          Save
        </Button>
      </div>
      {u && (
        <span className="faint small">
          Used {u.used.toLocaleString()}
          {u.limit > 0 ? ` of ${u.limit.toLocaleString()}` : ""} this {u.period}, resets {formatDateTime(u.resets)}.
        </span>
      )}
    </div>
  );
}

export const Integrations = withSettings("Optional integrations", (s) => (
  <div className="stack">
    <p className="muted small">
      These services need your own API key. Keys are stored in the database and never sent back to the browser. Lookups use them automatically when set; without a key the
      related sections are skipped.
    </p>
    <div className="form-grid">
      <Field label="Have I Been Pwned" hint={<>Breaches of an email address. <ExtLink href="https://haveibeenpwned.com/API/Key">Get a key</ExtLink></>}>
        <SecretInput k="hibp_key" s={s} />
      </Field>
      <Field label="Hunter.io" hint={<>Email verification and domain emails. <ExtLink href="https://hunter.io/api-keys">Get a key</ExtLink></>}>
        <SecretInput k="hunter_key" s={s} />
      </Field>
      <Field label="Shodan" hint={<>Open ports and services of an IP address. <ExtLink href="https://account.shodan.io/">Get a key</ExtLink></>}>
        <SecretInput k="shodan_key" s={s} />
      </Field>
      <Field label="OpenCorporates" hint="Optional; company search falls back to GLEIF without it.">
        <SecretInput k="opencorporates_token" s={s} />
      </Field>
      <Field label="Censys API ID">
        <TextSetting k="censys_id" s={s} />
      </Field>
      <Field label="Censys API secret" hint={<>Hosts and certificates. <ExtLink href="https://search.censys.io/account/api">Get credentials</ExtLink></>}>
        <SecretInput k="censys_secret" s={s} />
      </Field>
      <Field label="Intelligence X key" hint="Leak and paste search.">
        <SecretInput k="intelx_key" s={s} />
      </Field>
      <Field label="Intelligence X host" hint="Empty = free.intelx.io; paid plans use 2.intelx.io.">
        <TextSetting k="intelx_host" s={s} placeholder="free.intelx.io" />
      </Field>
    </div>
    <h4 style={{ margin: "8px 0 0" }}>Web search engines</h4>
    <p className="muted small">
      Scraped search engines often block automated searches or serve unrelated results. These engines use an official API, respect quotes and site: filters, and are tried
      before the scraped ones.
    </p>
    <div className="form-grid">
      <Field label="SearXNG instance" hint={<>Your own instance, with <code>json</code> enabled under <code>search.formats</code>. <ExtLink href="https://docs.searxng.org/">Docs</ExtLink></>}>
        <TextSetting k="searxng_url" s={s} placeholder="https://searx.example.org" />
      </Field>
      <Field label="Brave Search API key" hint={<>Free tier available. <ExtLink href="https://api-dashboard.search.brave.com/">Get a key</ExtLink></>}>
        <SecretInput k="brave_search_key" s={s} />
      </Field>
      <Field label="Brave Search API limit" hint="When reached, searches skip Brave and use the other engines until the period ends. Weeks run Monday to Sunday. Every request counts. Empty or 0 = no limit.">
        <SearchLimit prefix="brave_search" engine="Brave API" s={s} />
      </Field>
      <Field label="Google Programmable Search key" hint={<>Custom Search JSON API. Closed to new customers; Google shuts it down on 2027-01-01. <ExtLink href="https://developers.google.com/custom-search/v1/introduction">Get a key</ExtLink></>}>
        <SecretInput k="google_search_key" s={s} />
      </Field>
      <Field label="Google search engine ID (cx)" hint={<>Create an engine that searches the entire web. <ExtLink href="https://programmablesearchengine.google.com/">Control panel</ExtLink></>}>
        <TextSetting k="google_search_cx" s={s} />
      </Field>
      <Field label="Google Programmable Search limit" hint="Google gives 100 free searches a day, then charges per search.">
        <SearchLimit prefix="google_search" engine="Google API" s={s} />
      </Field>
      <Field
        label="Google Cloud Vision key"
        hint={<>For reverse image search: finds copies of a picture on other pages. The picture is sent to Google. <ExtLink href="https://cloud.google.com/vision/docs/detecting-web">Web detection</ExtLink></>}
      >
        <SecretInput k="vision_search_key" s={s} />
      </Field>
      <Field label="Reverse image search limit" hint="Google bills web detection per picture after a free monthly amount.">
        <SearchLimit prefix="vision_search" engine="Google Vision" s={s} />
      </Field>
    </div>
    <h4 style={{ margin: "8px 0 0" }}>In-case face recognition</h4>
    <p className="muted small">
      Matches a picture against the <strong>confirmed</strong> photos of people already in your case — to tell whether a discovered picture shows someone you already have,
      even with glasses on/off or across ages. It runs locally, with no external service. It needs a build made with{" "}
      <code>-tags recognize</code>; the model (non-commercial research license) is downloaded once on first use.
    </p>
    <div className="form-grid">
      <Field label="Enable face recognition" hint="Downloads the embedding model on first use and accepts its license. Without this, matching uses the face-framing heuristic only.">
        <FaceRecToggle s={s} />
      </Field>
      <Field label="ONNX Runtime library" hint={<>Path to <code>libonnxruntime.so</code> for your platform, if it is not on the default library path. Also settable with the <code>SEEKR_ORT_LIB</code> env var.</>}>
        <TextSetting k="ort_lib_path" s={s} placeholder="/opt/onnxruntime/lib/libonnxruntime.so" />
      </Field>
      <Field label="Match threshold" hint="Lowest face similarity (0–1) reported as the same person. Lower finds more at the cost of false matches. Default 0.36; tune on your own images.">
        <TextSetting k="face_match_threshold" s={s} placeholder="0.36" width={120} />
      </Field>
      <Field label="Model URL" hint="Optional: a different ONNX face-embedding model (112×112 input, 512-d output) to download instead of the default.">
        <TextSetting k="face_model_url" s={s} />
      </Field>
    </div>
  </div>
));

/** On/off toggle for the face_recognition setting ("on" / "off"). */
function FaceRecToggle({ s }: { s: SettingsT }) {
  const save = useSaveSettings();
  const on = s.face_recognition === "on";
  return (
    <label className="row" style={{ gap: 8 }}>
      <input type="checkbox" checked={on} onChange={(e) => save.mutate({ face_recognition: e.target.checked ? "on" : "off" })} />
      <span className="small">{on ? "Enabled" : "Disabled"}</span>
    </label>
  );
}

export const Notifications = withSettings("Notifications", (s) => <NotificationsBody s={s} />);

function NotificationsBody({ s }: { s: SettingsT }) {
  const toast = useToast();
  const test = useMutation({
    mutationFn: () => api.post<Record<string, string>>("/alerts/test"),
    onSuccess: (r) => toast(`Webhook: ${r.webhook} · Email: ${r.email}`, Object.values(r).some((v) => v !== "sent" && v !== "not configured")),
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <div className="stack">
      <p className="muted small">Alerts from monitors appear on the Alerts page. They can also be sent to a webhook (Slack, Mattermost, Discord, ntfy or your own endpoint) and by email.</p>
      <Field label="Webhook URL" hint="Receives a JSON POST with title, detail, url and person. Treated as a secret.">
        <SecretInput k="webhook_url" s={s} placeholder="https://hooks.slack.com/services/…" />
      </Field>
      <div className="form-grid">
        <Field label="SMTP host">
          <TextSetting k="smtp_host" s={s} placeholder="smtp.example.com" />
        </Field>
        <Field label="SMTP port" hint="587 (STARTTLS) or 465 (TLS).">
          <TextSetting k="smtp_port" s={s} placeholder="587" width={120} />
        </Field>
        <Field label="SMTP user">
          <TextSetting k="smtp_user" s={s} />
        </Field>
        <Field label="SMTP password">
          <SecretInput k="smtp_password" s={s} />
        </Field>
        <Field label="From">
          <TextSetting k="smtp_from" s={s} placeholder="seekr@example.com" />
        </Field>
        <Field label="To" hint="Comma-separated.">
          <TextSetting k="smtp_to" s={s} />
        </Field>
      </div>
      <div>
        <Button icon={<Send />} loading={test.isPending} onClick={() => test.mutate()}>
          Send test notification
        </Button>
      </div>
    </div>
  );
}

export const AIAgent = withSettings("Built-in AI agent", (s) => <AIAgentBody s={s} />);

interface AITest {
  ok: boolean;
  tool_calling?: boolean;
  reply?: string;
  error?: string;
  latency_ms: number;
  model: string;
}

function AIAgentBody({ s }: { s: SettingsT }) {
  const [result, setResult] = useState<AITest | null>(null);
  const test = useMutation({
    mutationFn: () => api.post<AITest>("/ai/test"),
    onSuccess: setResult,
    onError: (e) => setResult({ ok: false, error: errorMessage(e), latency_ms: 0, model: "" }),
  });
  return (
    <div className="stack">
      <p className="muted small">
        Instead of connecting an AI client over MCP, seekr can run <em>Research with AI</em> itself with any model behind an OpenAI-compatible API (OpenAI, OpenRouter, a
        local Ollama or LM Studio, and others). It uses the same tools and guardrails as MCP clients: everything it adds is a suggestion for you to review, lookups are
        rate limited and every tool call is in the audit log. The model must support tool calling.
      </p>
      <div className="form-grid">
        <Field label="API base URL" className="span-all" hint="The part before /chat/completions, e.g. https://api.openai.com/v1 or http://localhost:11434/v1 for Ollama.">
          <TextSetting k="ai_base_url" s={s} placeholder="https://api.example.com/v1" />
        </Field>
        <Field label="API key" hint="Sent as Authorization: Bearer. Leave empty for local servers without a key.">
          <SecretInput k="ai_api_key" s={s} />
        </Field>
        <Field label="Model" hint="The model ID as the API lists it (GET /v1/models).">
          <TextSetting k="ai_model" s={s} placeholder="provider/model-name" />
        </Field>
        <Field label="Tool calls per run" hint="The run stops and summarizes after this many tool calls. Default 40, at most 150.">
          <TextSetting k="ai_max_steps" s={s} placeholder="40" width={100} type="number" />
        </Field>
        <Field label="Token limit per run" hint="The run is told to finish when little is left and stops at the limit; you can resume it after raising it. Empty or 0 = no limit.">
          <TextSetting k="ai_run_token_limit" s={s} placeholder="No limit" width={130} type="number" />
        </Field>
        <Field label="Token limit for all runs" className="span-all" hint="Counts input and output tokens of runs, video analysis and connection tests. New runs are refused when it is used up. The last request can go slightly over. AI clients connected over MCP use their own account and do not count.">
          <SearchLimit prefix="ai_token" engine="AI tokens" unit="Tokens" width={130} s={s} />
        </Field>
      </div>
      <h4 style={{ margin: "8px 0 0" }}>Video analysis</h4>
      <p className="muted small">
        seekr downloads a video with yt-dlp, sends still pictures from it to a model that accepts images, and the sound to a speech-to-text model for the transcript.
      </p>
      <div className="form-grid">
        <Field label="Model for pictures" hint="Must accept images. Empty = the model above.">
          <TextSetting k="ai_vision_model" s={s} placeholder={String(s.ai_model || "provider/model-name")} />
        </Field>
        <Field label="Speech-to-text model" hint='For example whisper-1. Models with "diarize" in the name also tell speakers apart. Empty = no transcript.'>
          <TextSetting k="ai_transcribe_model" s={s} placeholder="whisper-1" />
        </Field>
        <Field label="Speech-to-text base URL" hint="The part before /audio/transcriptions. Empty = the API above, with its key.">
          <TextSetting k="ai_transcribe_url" s={s} placeholder="https://api.example.com/v1" />
        </Field>
        <Field label="Speech-to-text key" hint="Only needed for a separate URL.">
          <SecretInput k="ai_transcribe_key" s={s} />
        </Field>
      </div>
      <div className="row wrap">
        <Button loading={test.isPending} disabled={!s.ai_base_url || !s.ai_model} onClick={() => test.mutate()}>
          Test connection
        </Button>
        {result &&
          (result.ok ? (
            result.tool_calling ? (
              <Badge tone="success">Works, and the model calls tools ({(result.latency_ms / 1000).toFixed(1)} s)</Badge>
            ) : (
              <Badge tone="warning" title={result.reply}>
                Connected, but the model did not call the test tool: research will probably not work with it
              </Badge>
            )
          ) : (
            <Badge tone="danger" title={result.error}>
              {truncateText(result.error ?? "failed", 160)}
            </Badge>
          ))}
      </div>
    </div>
  );
}

function truncateText(s: string, n: number) {
  return s.length > n ? s.slice(0, n) + "…" : s;
}

export const Automation = withSettings("Automation limits", (s) => (
  <div className="stack">
    <p className="muted small">Limits for automatic expansion and AI clients, so one request cannot trigger an unbounded number of lookups against outside services.</p>
    <div className="form-grid">
      <Field label="Expansion depth" hint="How many hops an expansion follows from the starting identifiers. Default 2.">
        <TextSetting k="transform_max_depth" s={s} placeholder="2" width={100} type="number" />
      </Field>
      <Field label="Lookups per expansion" hint="Network lookups one expansion may make. Default 25.">
        <TextSetting k="transform_max_lookups" s={s} placeholder="25" width={100} type="number" />
      </Field>
      <Field label="MCP lookups per minute" hint="Per AI client. Default 20.">
        <TextSetting k="mcp_lookups_per_minute" s={s} placeholder="20" width={100} type="number" />
      </Field>
    </div>
  </div>
));

export const Metrics = withSettings("Metrics", (s) => (
  <div className="stack">
    <p className="muted small">
      <code>/metrics</code> serves Prometheus metrics to admins. With a token, a scraper can read them too, and nothing else in seekr.
    </p>
    <Field label="Metrics token" hint="Any long random value. The scraper sends it as Authorization: Bearer <token>.">
      <SecretInput k="metrics_token" s={s} />
    </Field>
  </div>
));

export function Tokens({ info }: { info: Info }) {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const q = useQuery({ queryKey: ["tokens"], queryFn: () => api.get<APIToken[]>("/tokens") });
  const [creating, setCreating] = useState(false);
  const [secret, setSecret] = useState("");
  const del = useMutation({
    mutationFn: (id: string) => api.del(`/tokens/${enc(id)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["tokens"] }),
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Card
      title="API tokens"
      actions={
        <Button size="sm" icon={<Plus />} onClick={() => setCreating(true)}>
          New token
        </Button>
      }
      bodyless
    >
      {!info.auth_enabled && (
        <div className="card-body">
          <Alert tone="warning">Login is disabled, so the web API is open to anyone who can reach seekr. Tokens are still required for the MCP endpoint.</Alert>
        </div>
      )}
      {q.isLoading ? (
        <Loading />
      ) : !q.data?.length ? (
        <Empty icon={<KeyRound />} title="No tokens">
          Tokens let scripts and AI clients (MCP) use seekr. Read-only tokens can search, read and run lookups, but cannot change data.
        </Empty>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Name</th>
                <th>Scope</th>
                {info.admin && <th>User</th>}
                <th>Created</th>
                <th>Last used</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {q.data.map((t) => (
                <tr key={t.id}>
                  <td>
                    <strong>{t.name}</strong>
                    <div className="small faint mono">{t.prefix}…</div>
                  </td>
                  <td>
                    <Badge tone={t.scope === "write" ? "warning" : undefined}>{t.scope === "write" ? "read & write" : "read-only"}</Badge>
                  </td>
                  {info.admin && <td>{t.username || <span className="faint">—</span>}</td>}
                  <td className="muted nowrap">{relativeTime(t.created_at)}</td>
                  <td className="muted nowrap">{t.last_used_at ? relativeTime(t.last_used_at) : "never"}</td>
                  <td style={{ textAlign: "right" }}>
                    <Button
                      size="sm"
                      variant="ghost"
                      iconOnly
                      icon={<Trash />}
                      title="Revoke token"
                      onClick={async () => {
                        if (await confirm({ title: `Revoke token ${t.name}?`, body: <p className="muted">Clients using it stop working immediately.</p>, confirm: "Revoke", danger: true }))
                          del.mutate(t.id);
                      }}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {creating && (
        <TokenDialog
          onClose={() => setCreating(false)}
          onCreated={(s) => {
            setCreating(false);
            setSecret(s);
          }}
        />
      )}
      {secret && (
        <Dialog title="Token created" onClose={() => setSecret("")} footer={<Button variant="primary" onClick={() => setSecret("")}>Done</Button>}>
          <div className="stack">
            <Alert tone="warning">Copy the token now. It is not shown again.</Alert>
            <div className="row">
              <input className="input mono" readOnly value={secret} onFocus={(e) => e.target.select()} />
              <Button icon={<Copy />} onClick={() => copyText(secret).then(() => toast("Copied"), (e) => toast(errorMessage(e), true))}>
                Copy
              </Button>
            </div>
          </div>
        </Dialog>
      )}
    </Card>
  );
}

function TokenDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (secret: string) => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState("");
  const [scope, setScope] = useState<"read" | "write">("read");
  const create = useMutation({
    mutationFn: () => api.post<{ token: APIToken; secret: string }>("/tokens", { name, scope }),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: ["tokens"] });
      onCreated(r.secret);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Dialog
      title="New API token"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!name.trim()} loading={create.isPending} onClick={() => create.mutate()}>
            Create
          </Button>
        </>
      }
    >
      <div className="stack">
        <Field label="Name" hint="Where the token is used, e.g. Claude Desktop.">
          <input className="input" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
        </Field>
        <Field label="Scope">
          <Segmented
            value={scope}
            onChange={setScope}
            options={[
              { id: "read", label: "Read-only" },
              { id: "write", label: "Read & write" },
            ]}
          />
        </Field>
        <p className="small muted">
          {scope === "read"
            ? "Can search and read people, cases and evidence and run lookups. Cannot change data."
            : "Can also run lookups and add data. Data added by AI clients is marked as suggested until you confirm it."}
        </p>
      </div>
    </Dialog>
  );
}

interface MCPInfo {
  endpoint: string;
  protocol_version: string;
  lookups_per_minute: number;
  tools: { name: string; title: string; write: boolean; lookup: boolean; description: string }[];
}

export function MCPSetup() {
  const q = useQuery({ queryKey: ["mcp-info"], queryFn: () => api.get<MCPInfo>("/mcp/info") });
  const [client, setClient] = useState<"stdio" | "http">("stdio");
  const toast = useToast();
  if (!q.data) return <Card title="AI clients (MCP)">{q.isError ? <Alert tone="danger">{errorMessage(q.error)}</Alert> : <Loading />}</Card>;
  const d = q.data;
  const stdio = JSON.stringify({ mcpServers: { seekr: { command: "seekr", args: ["mcp", "--read-only"] } } }, null, 2);
  const http = JSON.stringify({ mcpServers: { seekr: { type: "http", url: d.endpoint, headers: { Authorization: "Bearer <token>" } } } }, null, 2);
  const snippet = client === "stdio" ? stdio : http;
  return (
    <Card title="AI clients (MCP)">
      <div className="stack">
        <p className="muted small">
          seekr is a Model Context Protocol server, so Claude and other AI clients can search your data, run lookups and draft reports. Everything a client reads from the
          web is wrapped as untrusted data; everything it adds is marked as <em>suggested</em> and appears in the review queue. Lookups are limited to {d.lookups_per_minute}{" "}
          per minute per client and every call is in the audit log.
        </p>
        <Segmented
          value={client}
          onChange={setClient}
          options={[
            { id: "stdio", label: "Local (stdio)" },
            { id: "http", label: "Remote (HTTP)" },
          ]}
        />
        <p className="small">
          {client === "stdio" ? (
            <>
              Runs <code>seekr mcp</code> as a subprocess on the same machine. Drop <code>--read-only</code> to allow lookups and writes. Add this to the client's MCP config
              (e.g. <code>claude_desktop_config.json</code>), or run <code>claude mcp add seekr -- seekr mcp --read-only</code>.
            </>
          ) : (
            <>
              Connects to <code>{d.endpoint}</code> with an API token from above. Use HTTPS (a reverse proxy) when the client is on another machine.
            </>
          )}
        </p>
        <div style={{ position: "relative" }}>
          <pre className="code-block">{snippet}</pre>
          <Button size="sm" variant="ghost" iconOnly icon={<Copy />} title="Copy" style={{ position: "absolute", top: 6, right: 6 }} onClick={() => copyText(snippet).then(() => toast("Copied"), (e) => toast(errorMessage(e), true))} />
        </div>
        <details>
          <summary className="small">{d.tools.length} tools</summary>
          <div className="list" style={{ marginTop: 8 }}>
            {d.tools.map((t) => (
              <div key={t.name} className="list-item" style={{ alignItems: "flex-start" }}>
                <div className="grow">
                  <code>{t.name}</code> {t.lookup && <Badge tone="accent">lookup</Badge>} {t.write && <Badge tone="warning">write</Badge>}
                  <div className="small muted">{t.description}</div>
                </div>
              </div>
            ))}
          </div>
        </details>
      </div>
    </Card>
  );
}

export function AuditLog() {
  const [query, setQuery] = useState("");
  const [via, setVia] = useState("");
  const [pages, setPages] = useState<AuditEntry[][]>([]);
  const q = useQuery({
    queryKey: ["audit", query, via],
    queryFn: () => api.get<AuditEntry[]>(`/audit?limit=100&q=${enc(query)}&via=${enc(via)}`),
  });
  useEffect(() => setPages([]), [query, via]);
  const all = [...(q.data ?? []), ...pages.flat()];
  const more = useMutation({
    mutationFn: () => api.get<AuditEntry[]>(`/audit?limit=100&q=${enc(query)}&via=${enc(via)}&before=${all[all.length - 1]?.id ?? 0}`),
    onSuccess: (r) => setPages([...pages, r]),
  });
  const last = pages.length ? pages[pages.length - 1] : q.data;
  return (
    <Card
      title="Audit log"
      actions={
        <div className="row">
          <div className="search-input" style={{ width: 220 }}>
            <Search />
            <input className="input" placeholder="Filter" value={query} onChange={(e) => setQuery(e.target.value)} />
          </div>
          <select className="select" style={{ width: 110 }} value={via} onChange={(e) => setVia(e.target.value)}>
            <option value="">All</option>
            <option value="web">Web</option>
            <option value="api">API</option>
            <option value="mcp">MCP</option>
            <option value="system">System</option>
          </select>
        </div>
      }
      bodyless
    >
      {q.isLoading ? (
        <Loading />
      ) : all.length === 0 ? (
        <Empty title="No entries" />
      ) : (
        <div className="table-wrap" style={{ maxHeight: 480, overflow: "auto" }}>
          <table className="table">
            <thead>
              <tr>
                <th>Time</th>
                <th>Who</th>
                <th>Action</th>
                <th>Target</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {all.map((e) => (
                <tr key={e.id}>
                  <td className="nowrap muted small">{formatDateTime(e.at)}</td>
                  <td className="nowrap">
                    {e.actor || <span className="faint">anonymous</span>} <Badge>{e.via}</Badge>
                  </td>
                  <td className="nowrap">{e.action}</td>
                  <td className="small mono truncate" style={{ maxWidth: 320 }} title={e.target + (e.detail ? `\n${e.detail}` : "")}>
                    {e.target}
                  </td>
                  <td>
                    <span className={e.status >= 400 ? "danger-text" : "muted"}>{e.status || ""}</span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {last && last.length === 100 && (
        <div className="card-body">
          <Button size="sm" loading={more.isPending} onClick={() => more.mutate()}>
            Load older
          </Button>
        </div>
      )}
    </Card>
  );
}

export function HealthTable() {
  const q = useQuery({ queryKey: ["service-health"], queryFn: () => api.get<ServiceHealth[]>("/services/health") });
  const [onlyFailing, setOnlyFailing] = useState(true);
  const rows = (q.data ?? []).filter((h) => !onlyFailing || h.error_streak > 0).sort((a, b) => b.error_streak - a.error_streak || a.service.localeCompare(b.service));
  const failing = (q.data ?? []).filter((h) => h.error_streak > 0).length;
  return (
    <Card
      title="Service health"
      actions={
        <Segmented
          value={onlyFailing ? "failing" : "all"}
          onChange={(v) => setOnlyFailing(v === "failing")}
          options={[
            { id: "failing", label: `Failing (${failing})` },
            { id: "all", label: `All (${q.data?.length ?? 0})` },
          ]}
        />
      }
      bodyless
    >
      <div className="card-body">
        <p className="muted small">
          Recorded from real username scans. A service that keeps erroring may have changed its site or be blocking your IP; results from it are reported as errors, not as
          "not found".
        </p>
      </div>
      {q.isLoading ? (
        <Loading />
      ) : rows.length === 0 ? (
        <Empty title={onlyFailing ? "No failing services" : "No checks recorded yet"}>{onlyFailing ? "All services answered as expected on their last check." : "Run a username scan first."}</Empty>
      ) : (
        <div className="table-wrap" style={{ maxHeight: 420, overflow: "auto" }}>
          <table className="table">
            <thead>
              <tr>
                <th>Service</th>
                <th>Last result</th>
                <th>Last OK</th>
                <th style={{ textAlign: "right" }}>Errors</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((h) => (
                <tr key={h.service}>
                  <td>
                    <strong>{h.service}</strong>
                    {h.last_error && <div className="small danger-text truncate" style={{ maxWidth: 380 }} title={h.last_error}>{h.last_error}</div>}
                  </td>
                  <td className="nowrap">
                    <Badge tone={h.error_streak > 0 ? "danger" : "success"}>{h.last_status}</Badge> <span className="small muted">{relativeTime(h.last_checked)}</span>
                  </td>
                  <td className="nowrap muted">{h.last_ok ? relativeTime(h.last_ok) : "never"}</td>
                  <td className="nowrap" style={{ textAlign: "right" }}>
                    {h.errors}/{h.checks}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

const CSV_TYPES = [
  { id: "people", label: "People" },
  { id: "identifiers", label: "Identifiers" },
  { id: "accounts", label: "Accounts" },
  { id: "relations", label: "Relations" },
  { id: "links", label: "Links (Maltego)" },
];

export function Exports({ info }: { info: Info }) {
  const toast = useToast();
  const [pass, setPass] = useState({ a: "", b: "" });
  const backup = useMutation({
    mutationFn: async () => {
      const res = await fetch("/api/export/encrypted", {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Seekr": "1" },
        body: JSON.stringify({ passphrase: pass.a }),
      });
      if (!res.ok) throw new Error((await res.json().catch(() => null))?.error ?? res.statusText);
      const blob = await res.blob();
      const name = res.headers.get("Content-Disposition")?.match(/filename="?([^"]+)"?/)?.[1] ?? "seekr-backup.seekrenc";
      const a = document.createElement("a");
      a.href = URL.createObjectURL(blob);
      a.download = name;
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 1000);
    },
    onSuccess: () => {
      setPass({ a: "", b: "" });
      toast("Encrypted backup downloaded");
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Card title="Exports">
      <div className="stack">
        <div className="stack-sm">
          <h3>Spreadsheets and graph tools</h3>
          <p className="muted small">CSV files open in Excel or LibreOffice; the links file imports into Maltego or Gephi as an edge list. Only people you can see are exported.</p>
          <div className="row wrap">
            {CSV_TYPES.map((t) => (
              <a key={t.id} className="btn" href={`/api/export/csv?type=${t.id}`} download>
                <Download /> {t.label}
              </a>
            ))}
          </div>
        </div>
        <div className="stack-sm">
          <h3>Threat intelligence</h3>
          <p className="muted small">A STIX 2.1 bundle with identities, observables (emails, domains, IPs, URLs, accounts) and relationships, for MISP, OpenCTI and similar platforms.</p>
          <div>
            <a className="btn" href="/api/export/stix" download>
              <Download /> STIX bundle
            </a>
          </div>
        </div>
        {info.admin && (
          <div className="stack-sm">
            <h3>
              <Lock size={14} /> Encrypted backup
            </h3>
            <p className="muted small">
              The whole database, encrypted with your passphrase (scrypt + AES-256-GCM). Restore with <code>seekr restore &lt;file&gt;</code>. The database on disk itself is not
              encrypted; use disk encryption on the machine running seekr.
            </p>
            <div className="row wrap">
              <input className="input" style={{ width: 220 }} type="password" placeholder="Passphrase (min. 8)" autoComplete="new-password" value={pass.a} onChange={(e) => setPass({ ...pass, a: e.target.value })} />
              <input className="input" style={{ width: 220 }} type="password" placeholder="Repeat passphrase" autoComplete="new-password" value={pass.b} onChange={(e) => setPass({ ...pass, b: e.target.value })} />
              <Button icon={<Download />} disabled={pass.a.length < 8 || pass.a !== pass.b} loading={backup.isPending} onClick={() => backup.mutate()}>
                Download backup
              </Button>
            </div>
            {pass.b && pass.a !== pass.b && <span className="small danger-text">Passphrases differ.</span>}
          </div>
        )}
      </div>
    </Card>
  );
}

export function SiteLists({ admin }: { admin: boolean }) {
  const q = useSiteLists();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const saveSettings = useSaveSettings();
  const refresh = (d?: SiteListState) => {
    if (d) qc.setQueryData(["sitelists"], d);
    else qc.invalidateQueries({ queryKey: ["sitelists"] });
    qc.invalidateQueries({ queryKey: ["services"] });
  };
  const update = useMutation({
    mutationFn: (id: string) => api.post<SiteListState>(`/services/lists/${enc(id)}/update`),
    onSuccess: (d, id) => {
      refresh(d);
      toast(`${d.lists.find((l) => l.id === id)?.name} updated`);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const remove = useMutation({ mutationFn: (id: string) => api.del(`/services/lists/${enc(id)}`), onSuccess: () => refresh(), onError: (e) => toast(errorMessage(e), true) });
  const set = (body: Record<string, string | boolean>) => saveSettings.mutate(body, { onSuccess: () => refresh() });
  const [top, setTop] = useState<string | null>(null);
  if (!q.data) return <Card title="Site lists">{q.isError ? <Alert tone="danger">{errorMessage(q.error)}</Alert> : <Loading />}</Card>;
  const d = q.data;
  return (
    <Card title={`Site lists · ${d.total} sites in total`}>
      <div className="stack">
        <p className="muted small">
          Other username-search projects publish the sites they check. seekr can use their lists directly, so a scan covers hundreds or thousands of sites without
          installing those tools. Imported sites never replace seekr's own or your custom services, and they are checked with seekr's scanner (results land in the same
          review queue). Their checks are maintained by the projects' communities and fail more often; the Service health table shows which ones.
        </p>
        <div className="table-wrap card">
          <table className="table">
            <thead>
              <tr>
                <th>List</th>
                <th style={{ textAlign: "right" }}>Sites</th>
                <th>Updated</th>
                <th>Use in scans</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {d.lists.map((l) => (
                <tr key={l.id}>
                  <td>
                    <ExtLink href={l.homepage}>{l.name}</ExtLink>
                    <div className="small faint">{l.license}</div>
                    {l.error && <div className="small danger-text">{l.error}</div>}
                  </td>
                  <td style={{ textAlign: "right" }} className="nowrap">
                    {l.downloaded ? (
                      <>
                        {l.sites}
                        {l.enabled && <div className="small faint">{l.used} new</div>}
                      </>
                    ) : (
                      <span className="faint">—</span>
                    )}
                  </td>
                  <td className="muted nowrap">{l.updated_at ? relativeTime(l.updated_at) : "not downloaded"}</td>
                  <td>
                    <input type="checkbox" checked={l.enabled} disabled={!admin || !l.downloaded} onChange={(e) => set({ [`sitelist_${l.id}`]: e.target.checked })} aria-label={`Use ${l.name}`} />
                  </td>
                  <td className="nowrap" style={{ textAlign: "right" }}>
                    {admin && (
                      <>
                        <Button size="sm" icon={<Download />} loading={update.isPending && update.variables === l.id} disabled={!d.available} onClick={() => update.mutate(l.id)}>
                          {l.downloaded ? "Update" : "Download"}
                        </Button>
                        {l.downloaded && (
                          <Button
                            size="sm"
                            variant="ghost"
                            iconOnly
                            icon={<Trash />}
                            title="Remove list"
                            onClick={async () => {
                              if (await confirm({ title: `Remove ${l.name}?`, body: <p className="muted">Accounts already found stay. You can download the list again later.</p>, confirm: "Remove", danger: true }))
                                remove.mutate(l.id);
                            }}
                          />
                        )}
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {admin && (
          <div className="stack-sm">
            <label className="row">
              <input type="checkbox" checked={d.nsfw} onChange={(e) => set({ sitelist_nsfw: e.target.checked })} />
              Include adult sites
            </label>
            <label className="row">
              <input type="checkbox" checked={d.protected} onChange={(e) => set({ sitelist_protected: e.target.checked })} />
              Include sites behind bot protection (Cloudflare and similar). They mostly produce errors.
            </label>
            <div className="row">
              <span>Maigret: use the</span>
              <input className="input" type="number" min={0} style={{ width: 100 }} value={top ?? String(d.maigret_top)} onChange={(e) => setTop(e.target.value)} />
              <span>most popular sites (0 = all, about 14,000; slow).</span>
              <Button size="sm" disabled={top === null || top === String(d.maigret_top)} onClick={() => set({ sitelist_maigret_top: top ?? "" })}>
                Apply
              </Button>
            </div>
          </div>
        )}
      </div>
    </Card>
  );
}
