import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Plug, Plus, RefreshCw, Trash } from "lucide-react";
import { useState } from "react";
import { api, enc, errorMessage } from "../lib/api";
import { formatDate, relativeTime } from "../lib/format";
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
}

interface Site {
  domain: string;
  name: string;
  aliases?: string[];
  required: string[];
  test_url: string;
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
          Use a separate research account, not your personal one: the account can see what it is used for, sites may flag or block accounts used by automation, and
          anyone who can run lookups in seekr can read pages as this account. seekr waits a few seconds between logged-in requests to the same site.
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
                  {s.last_status && s.last_status.startsWith("error") && <div className="small" style={{ color: "var(--danger)" }}>{s.last_status}</div>}
                </div>
                <div className="row" style={{ gap: 4 }}>
                  <Button size="sm" icon={<Plug />} loading={testing === s.domain} onClick={() => test(s.domain)} title="Open a page that needs a login and check the result">
                    Test
                  </Button>
                  <Button size="sm" variant="ghost" iconOnly icon={<RefreshCw />} title="Replace the cookies" onClick={() => setEditing({ domain: s.domain })} />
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
  const [ua, setUA] = useState(existing?.user_agent ?? "");
  const qc = useQueryClient();
  const toast = useToast();
  const site = sites.find((s) => s.domain === choice);
  const domain = choice === "other" ? custom.trim() : choice;
  const save = useMutation({
    mutationFn: () => api.put<SiteSession>(`/site-sessions/${enc(domain)}`, { cookies, label, user_agent: ua }),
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
      title={existing ? `Replace the ${existing.site} login` : "Add a site login"}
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
        <Field label="Cookies" hint={existing ? "Leave empty to keep the saved cookies and only change the account name or user agent." : "Cookie header, JSON export or cookies.txt."}>
          <textarea className="input mono" rows={5} style={{ height: "auto", minHeight: 110 }} value={cookies} onChange={(e) => setCookies(e.target.value)} placeholder={example} spellCheck={false} autoComplete="off" />
        </Field>
        <details>
          <summary className="small">User agent (optional)</summary>
          <div className="stack" style={{ marginTop: 8 }}>
            <p className="small muted">Some sites end a session that suddenly comes from another browser. Using the user agent of the browser you logged in with helps.</p>
            <div className="row" style={{ gap: 8 }}>
              <input className="input grow mono" value={ua} onChange={(e) => setUA(e.target.value)} placeholder="Default user agent" />
              <Button size="sm" onClick={() => setUA(navigator.userAgent)} title="Use the user agent of the browser you are using now">
                This browser
              </Button>
            </div>
          </div>
        </details>
      </div>
    </Dialog>
  );
}
