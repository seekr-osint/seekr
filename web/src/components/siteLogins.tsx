import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Play, Plug, Plus, RefreshCw, Trash } from "lucide-react";
import { useState } from "react";
import { api, enc, errorMessage } from "../lib/api";
import { formatDate, formatDateTime, relativeTime } from "../lib/format";
import { Alert, Badge, Button, Card, Dialog, Empty, Field, Loading, useConfirm, useToast } from "./ui";

interface SiteSession {
  domain: string;
  site: string;
  label: string;
  cookie_names: string[];
  user_agent?: string;
  added_at: string;
  last_used?: string;
  last_status?: string;
  expires_at?: string;
  expired: boolean;
  proxy?: string;
  interval_seconds: number;
  daily_cap: number;
  used_today: number;
  paused_until?: string;
  pause_reason?: string;
  custom_limits: boolean;
}

interface Site {
  domain: string;
  name: string;
  aliases?: string[];
  required: string[];
  test_url: string;
  interval_seconds: number;
  daily_cap: number;
}

interface SessionsResponse {
  sessions: SiteSession[];
  sites: Site[];
  browser: boolean;
}

/** Saved logins that let lookups and AI clients read pages behind a login. */
export function SiteLogins() {
  const q = useQuery({ queryKey: ["site-sessions"], queryFn: () => api.get<SessionsResponse>("/site-sessions") });
  const [editing, setEditing] = useState<{ domain?: string } | null>(null);
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [testing, setTesting] = useState("");
  const test = async (domain: string) => {
    setTesting(domain);
    try {
      const r = await api.post<{ ok: boolean; message: string }>(`/site-sessions/${enc(domain)}/test`, {});
      toast(r.message, !r.ok);
    } catch (e) {
      toast(errorMessage(e), true);
    } finally {
      setTesting("");
      qc.invalidateQueries({ queryKey: ["site-sessions"] });
    }
  };
  const resume = useMutation({
    mutationFn: (domain: string) => api.post(`/site-sessions/${enc(domain)}/resume`, {}),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["site-sessions"] }),
    onError: (e) => toast(errorMessage(e), true),
  });
  const remove = useMutation({
    mutationFn: (domain: string) => api.del(`/site-sessions/${enc(domain)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["site-sessions"] }),
    onError: (e) => toast(errorMessage(e), true),
  });
  const d = q.data;
  return (
    <Card
      title="Site logins"
      actions={
        <Button size="sm" icon={<Plus />} onClick={() => setEditing({})}>
          Add login
        </Button>
      }
    >
      <div className="stack">
        <p className="muted small">
          X, Instagram, Facebook, LinkedIn and similar sites show little without a login. Save the login cookies of an account here and seekr opens those sites in a
          headless browser logged in as that account, for <em>Read web page</em> (the AI's <code>read_page</code>) and for page captures. AI clients get the page content,
          never the cookies, and cannot add or change logins.
        </p>
        <Alert tone="warning">
          Use a separate research account, not your personal one: sites may flag or block accounts used by automation, and anyone who can run lookups in seekr
          can read pages as this account. To look like one careful person, seekr keeps one browser profile per login, spaces out page loads at irregular intervals,
          stops at a daily page limit, reuses pages read in the last 3 hours, and pauses a login as soon as the site shows a security check or rate limit.
        </Alert>
        {d && !d.browser && (
          <Alert tone="danger">
            No Chromium-based browser was found on the server. Without one, pages are fetched without running their scripts, and X and Instagram stay empty. Install
            Chromium or set <code>capture.browser_path</code> (the Docker image includes it).
          </Alert>
        )}
        {q.isLoading && <Loading />}
        {q.error && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
        {d && d.sessions.length === 0 && (
          <Empty icon={<KeyRound />} title="No site logins">
            Add one to let seekr read pages that need an account.
          </Empty>
        )}
        {d && d.sessions.length > 0 && (
          <div className="list">
            {d.sessions.map((s) => (
              <div key={s.domain} className="list-item" style={{ alignItems: "flex-start" }}>
                <div className="grow">
                  <div className="row wrap" style={{ gap: 6 }}>
                    <strong>{s.site}</strong>
                    {s.label && <span className="muted">{s.label}</span>}
                    <StatusBadge s={s} />
                  </div>
                  <div className="small muted">
                    {s.domain} · cookies {s.cookie_names.join(", ")} · added {formatDate(s.added_at)}
                    {s.last_used && <> · last used {relativeTime(s.last_used)}</>}
                    {s.expires_at && <> · {s.expired ? "expired" : "expires"} {formatDate(s.expires_at)}</>}
                  </div>
                  <div className="small muted">
                    {s.used_today} of {s.daily_cap} pages today · about every {s.interval_seconds}s{s.proxy ? <> · via {s.proxy}</> : " · default connection"}
                  </div>
                  {s.paused_until && (
                    <div className="small" style={{ color: "var(--warning, #b7791f)" }}>
                      Paused until {formatDateTime(s.paused_until)}: {s.pause_reason}. Check the account in your browser before resuming.
                    </div>
                  )}
                  {s.last_status && s.last_status.startsWith("error") && <div className="small" style={{ color: "var(--danger)" }}>{s.last_status}</div>}
                </div>
                <div className="row" style={{ gap: 4 }}>
                  {s.paused_until && (
                    <Button size="sm" icon={<Play />} loading={resume.isPending} onClick={() => resume.mutate(s.domain)} title="Use the login again now">
                      Resume
                    </Button>
                  )}
                  <Button size="sm" icon={<Plug />} loading={testing === s.domain} onClick={() => test(s.domain)} title="Open a page that needs a login and check the result">
                    Test
                  </Button>
                  <Button size="sm" variant="ghost" iconOnly icon={<RefreshCw />} title="Edit: replace the cookies or change limits" onClick={() => setEditing({ domain: s.domain })} />
                  <Button
                    size="sm"
                    variant="ghost"
                    iconOnly
                    icon={<Trash />}
                    title="Remove"
                    onClick={async () => {
                      if (await confirm({ title: `Remove the ${s.site} login?`, body: "seekr deletes the saved cookies. The account stays logged in elsewhere.", confirm: "Remove", danger: true }))
                        remove.mutate(s.domain);
                    }}
                  />
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
      {editing && d && <LoginDialog sites={d.sites} existing={d.sessions.find((s) => s.domain === editing.domain)} onClose={() => setEditing(null)} />}
    </Card>
  );
}

function StatusBadge({ s }: { s: SiteSession }) {
  if (s.paused_until) return <Badge tone="warning">paused</Badge>;
  if (s.expired) return <Badge tone="danger">expired</Badge>;
  if (!s.last_status) return <Badge>not used yet</Badge>;
  if (s.last_status === "ok") return <Badge tone="success">working</Badge>;
  if (s.last_status === "login required") return <Badge tone="warning" title="The site showed its login page">login required</Badge>;
  return <Badge tone="danger">error</Badge>;
}

function LoginDialog({ sites, existing, onClose }: { sites: Site[]; existing?: SiteSession; onClose: () => void }) {
  const known = existing ? sites.find((s) => s.domain === existing.domain) : sites[0];
  const [choice, setChoice] = useState(existing ? (known ? known.domain : "other") : sites[0].domain);
  const [custom, setCustom] = useState(existing && !known ? existing.domain : "");
  const [label, setLabel] = useState(existing?.label ?? "");
  const [cookies, setCookies] = useState("");
  // The user agent of the browser you log in with keeps the session consistent.
  const [ua, setUA] = useState(existing ? (existing.user_agent ?? "") : navigator.userAgent);
  const [proxy, setProxy] = useState(existing?.proxy ?? "");
  const [intervalSecs, setIntervalSecs] = useState(existing?.custom_limits ? String(existing.interval_seconds) : "");
  const [cap, setCap] = useState(existing?.custom_limits ? String(existing.daily_cap) : "");
  const qc = useQueryClient();
  const toast = useToast();
  const site = sites.find((s) => s.domain === choice);
  const domain = choice === "other" ? custom.trim() : choice;
  const save = useMutation({
    mutationFn: () =>
      api.put<SiteSession>(`/site-sessions/${enc(domain)}`, {
        cookies,
        label,
        user_agent: ua,
        proxy,
        interval_seconds: Number(intervalSecs) || 0,
        daily_cap: Number(cap) || 0,
      }),
    onSuccess: (s) => {
      qc.invalidateQueries({ queryKey: ["site-sessions"] });
      toast(`${s.site} login saved`);
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const example = site ? site.required.map((c) => `${c}=…`).join("; ") : "name=value; name2=value2";
  return (
    <Dialog
      title={existing ? `Edit the ${existing.site} login` : "Add a site login"}
      wide
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={save.isPending} disabled={!domain || (!cookies.trim() && !existing)} onClick={() => save.mutate()}>
            Save
          </Button>
        </>
      }
    >
      <div className="stack">
        <div className="row wrap" style={{ gap: 12, alignItems: "flex-start" }}>
          <Field label="Site">
            <select className="input" value={choice} onChange={(e) => setChoice(e.target.value)} disabled={!!existing}>
              {sites.map((s) => (
                <option key={s.domain} value={s.domain}>
                  {s.name}
                </option>
              ))}
              <option value="other">Other site…</option>
            </select>
          </Field>
          {choice === "other" && (
            <Field label="Domain">
              <input className="input" value={custom} onChange={(e) => setCustom(e.target.value)} placeholder="example.com" disabled={!!existing} />
            </Field>
          )}
          <Field label="Account" hint="Shown in results, e.g. @research_acct">
            <input className="input" value={label} onChange={(e) => setLabel(e.target.value)} placeholder="@research_acct" />
          </Field>
        </div>
        <ol className="small" style={{ paddingLeft: 18, margin: 0 }}>
          <li>
            Log in to {site?.name ?? "the site"} in your browser with the research account (a separate browser profile keeps it apart from your own accounts).
          </li>
          <li>
            Open the developer tools (F12) → <strong>Application</strong> (Chrome, Edge) or <strong>Storage</strong> (Firefox) → Cookies →{" "}
            <code>https://{site ? (site.domain === "x.com" ? "x.com" : "www." + site.domain) : domain || "the site"}</code>.
          </li>
          <li>
            Copy {site ? <>the values of {site.required.map((c, i) => <span key={c}>{i > 0 && " and "}<code>{c}</code></span>)}</> : "the login cookies"} and paste them
            as <code>{example}</code>. Or export all cookies of the site with an extension such as Cookie-Editor (Export → JSON) and paste the export.
          </li>
          <li>Do not log out in the browser afterwards: that ends the session. Close the tab instead.</li>
        </ol>
        <Field label="Cookies" hint={existing ? "Leave empty to keep the saved cookies and only change the other settings. New cookies start a new browser profile." : "Cookie header, JSON export or cookies.txt."}>
          <textarea className="input mono" rows={5} style={{ height: "auto", minHeight: 110 }} value={cookies} onChange={(e) => setCookies(e.target.value)} placeholder={example} spellCheck={false} autoComplete="off" />
        </Field>
        <details>
          <summary className="small">User agent, limits and connection</summary>
          <div className="stack" style={{ marginTop: 8 }}>
            <Field label="User agent" hint="Sites may end a session that suddenly comes from another browser: use the one you logged in with. This browser fills in the one you are using now.">
              <div className="row" style={{ gap: 8 }}>
                <input className="input grow mono" value={ua} onChange={(e) => setUA(e.target.value)} placeholder="seekr's default user agent" />
                <Button size="sm" onClick={() => setUA(navigator.userAgent)} title="Use the user agent of the browser you are using now">
                  This browser
                </Button>
              </div>
            </Field>
            <div className="row wrap" style={{ gap: 12, alignItems: "flex-start" }}>
              <Field label="Seconds between pages" hint={`Default ${site?.interval_seconds ?? 8}, varied at random.`}>
                <input className="input" type="number" min={0} max={3600} style={{ width: 120 }} value={intervalSecs} onChange={(e) => setIntervalSecs(e.target.value)} placeholder={String(site?.interval_seconds ?? 8)} />
              </Field>
              <Field label="Pages per day" hint={`Default ${site?.daily_cap ?? 100}.`}>
                <input className="input" type="number" min={0} max={10000} style={{ width: 120 }} value={cap} onChange={(e) => setCap(e.target.value)} placeholder={String(site?.daily_cap ?? 100)} />
              </Field>
            </div>
            <Field
              label="Connection"
              hint="A proxy this login always uses, so the account is seen from the same place every time (also ignoring case proxies). Empty: seekr's default connection, which for a NAS at home is your home connection."
            >
              <input className="input mono" value={proxy} onChange={(e) => setProxy(e.target.value)} placeholder="socks5://host:1080" />
            </Field>
          </div>
        </details>
      </div>
    </Dialog>
  );
}
