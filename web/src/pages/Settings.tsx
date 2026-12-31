import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { SiteLogins } from "../components/siteLogins";
import { ExtensionSetup } from "../components/extensionSetup";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Download, KeyRound, ShieldOff, Trash, Upload } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { Info, Settings as SettingsT, User } from "../lib/types";
import { ACCENTS, ACCENT_SWATCH, getAccent, getThemeMode, setAccent, setThemeMode, type Accent, type ThemeMode } from "../lib/theme";
import { formatDate } from "../lib/format";
import { Alert, Badge, Button, Card, Dialog, ExtLink, Field, Loading, Segmented, Tabs, useConfirm, useToast } from "../components/ui";
import { AIAgent, AuditLog, Automation, Exports, HealthTable, Integrations, MCPSetup, Metrics, Notifications, SiteLists, Tokens } from "./SettingsExtra";
import { useInfo } from "../App";
import { useServices } from "./person/AccountsTab";
import { RegionSelect } from "../components/RegionSelect";
import { TwoFactorCard } from "../components/twoFactor";
import { CSVImport } from "../components/csvImport";
import { SSOCard } from "../components/sso";
import { ScheduledBackups } from "../components/backups";

type SectionId = "general" | "integrations" | "access" | "data" | "services";

export default function Settings() {
  const info = useInfo();
  const [params, setParams] = useSearchParams();
  const tab = (params.get("tab") as SectionId) || "general";
  const i = info.data;
  const admin = !!i?.admin;
  return (
    <div className="page" style={{ maxWidth: 960 }}>
      <div className="page-header">
        <div>
          <h1>Settings</h1>
          <p className="subtitle">seekr {i?.version} · database schema v{i?.schema_version}</p>
        </div>
      </div>
      <Tabs<SectionId>
        active={tab}
        onChange={(t) => setParams(t === "general" ? {} : { tab: t }, { replace: true })}
        tabs={[
          { id: "general", label: "General" },
          ...(admin ? [{ id: "integrations" as const, label: "Integrations & alerts" }] : []),
          { id: "access", label: "Access & AI" },
          { id: "data", label: "Data" },
          { id: "services", label: "Services" },
        ]}
      />
      <div className="stack" style={{ marginTop: 20 }}>
        {tab === "general" && (
          <>
            <Appearance />
            {admin && <Lookups />}
            {admin && <ServerConfig />}
            <UpdateCheck />
          </>
        )}
        {tab === "integrations" && admin && (
          <>
            <Integrations />
            <Notifications />
            <Automation />
            <Metrics />
          </>
        )}
        {tab === "access" && i && (
          <>
            {i.auth_enabled && <Users info={i} />}
            {i.auth_enabled && <TwoFactorCard />}
            {i.auth_enabled && admin && <SSOCard />}
            <Tokens info={i} />
            <MCPSetup />
            {admin && <AIAgent />}
            <ExtensionSetup />
            {admin && <SiteLogins />}
            {admin && <AuditLog />}
          </>
        )}
        {tab === "data" && i && (
          <>
            {admin && <Data />}
            {admin && <CSVImport />}
            {admin && <ScheduledBackups />}
            <Exports info={i} />
          </>
        )}
        {tab === "services" && (
          <>
            <SiteLists admin={admin} />
            <HealthTable />
            {admin && <Services />}
          </>
        )}
      </div>
    </div>
  );
}

function Appearance() {
  const [mode, setMode] = useState<ThemeMode>(getThemeMode());
  const [accent, setAcc] = useState<Accent>(getAccent());
  return (
    <Card title="Appearance">
      <div className="form-grid">
        <Field label="Theme">
          <Segmented<ThemeMode>
            value={mode}
            onChange={(m) => {
              setMode(m);
              setThemeMode(m);
            }}
            options={[
              { id: "system", label: "System" },
              { id: "light", label: "Light" },
              { id: "dark", label: "Dark" },
            ]}
          />
        </Field>
        <Field label="Accent color">
          <div className="swatches">
            {ACCENTS.map((a) => (
              <button
                key={a}
                className={accent === a ? "swatch active" : "swatch"}
                style={{ background: ACCENT_SWATCH[a] }}
                title={a}
                aria-label={a}
                onClick={() => {
                  setAcc(a);
                  setAccent(a);
                }}
              >
                {accent === a && <Check size={14} color="#fff" />}
              </button>
            ))}
          </div>
        </Field>
      </div>
    </Card>
  );
}

function Lookups() {
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: ["settings"], queryFn: () => api.get<SettingsT>("/settings") });
  const [token, setToken] = useState("");
  const [region, setRegion] = useState("");
  useEffect(() => {
    if (q.data) setRegion(q.data.phone_region);
  }, [q.data]);
  const save = useMutation({
    mutationFn: (body: Record<string, string | boolean>) => api.put<SettingsT>("/settings", body),
    onSuccess: (d) => {
      qc.setQueryData(["settings"], d);
      setToken("");
      toast("Saved");
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  if (!q.data) return <Card title="Lookups">{q.isError ? <Alert tone="danger">{errorMessage(q.error)}</Alert> : <Loading />}</Card>;
  return (
    <Card title="Lookups">
      <div className="stack">
        <Field
          label="GitHub token"
          hint={
            <>
              Optional. Raises GitHub's rate limit for account scans, commit email search and the GitHub tool. A{" "}
              <ExtLink href="https://github.com/settings/personal-access-tokens/new">fine-grained token</ExtLink> without any permissions is enough. Stored in the database, never sent to the browser.
            </>
          }
        >
          <div className="row">
            <input
              className="input"
              type="password"
              autoComplete="off"
              placeholder={q.data.github_token_set ? "•••••••• (set)" : "github_pat_…"}
              value={token}
              onChange={(e) => setToken(e.target.value)}
            />
            <Button disabled={!token} onClick={() => save.mutate({ github_token: token })}>
              Save
            </Button>
            {q.data.github_token_set && (
              <Button variant="ghost" onClick={() => save.mutate({ github_token: "" })}>
                Remove
              </Button>
            )}
          </div>
        </Field>
        <Field label="Default country for phone numbers" hint="Used for local numbers written without + and country code, e.g. 030 1234567. Numbers with +country code work regardless.">
          <div className="row">
            <RegionSelect value={region} onChange={setRegion} style={{ width: 260 }} />
            <Button disabled={region === q.data.phone_region} onClick={() => save.mutate({ phone_region: region })}>
              Save
            </Button>
          </div>
        </Field>
        <label className="row">
          <input type="checkbox" checked={q.data.graph_physics} onChange={(e) => save.mutate({ graph_physics: e.target.checked })} />
          Animate the graph (physics simulation). Turn off for large databases.
        </label>
        <label className="row">
          <input type="checkbox" checked={q.data.avatar_history} onChange={(e) => save.mutate({ avatar_history: e.target.checked })} />
          Keep a copy of every profile picture when accounts are checked, so replaced pictures stay in the profile history.
        </label>
        <Field label="Disk space for downloaded channel videos (MB)" hint="For the videos of all accounts together. Empty = 10240 MB, 0 = no limit. Limits per account are set in the account's video dialog.">
          <VideoStorageSetting value={String(q.data.video_storage_limit ?? "")} onSave={(v) => save.mutate({ video_storage_limit: v })} />
        </Field>
      </div>
    </Card>
  );
}

function VideoStorageSetting({ value, onSave }: { value: string; onSave: (v: string) => void }) {
  const [v, setV] = useState(value);
  return (
    <div className="row">
      <input className="input" type="number" min={0} style={{ width: 140 }} value={v} placeholder="10240" onChange={(e) => setV(e.target.value)} />
      <Button disabled={v === value} onClick={() => onSave(v)}>
        Save
      </Button>
    </div>
  );
}

function Data() {
  const fileRef = useRef<HTMLInputElement>(null);
  const qc = useQueryClient();
  const toast = useToast();
  const imp = useMutation({
    mutationFn: async (f: File) => api.post<{ people: number; skipped: number; organizations: number }>("/import", await f.text()),
    onSuccess: (r) => {
      qc.invalidateQueries();
      toast(`Imported ${r.people} people and ${r.organizations} organizations${r.skipped ? `, skipped ${r.skipped} already present` : ""}`);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Card title="Data">
      <div className="stack-sm">
        <p className="muted">
          Export everything (people, identifiers, accounts with history, relations, organizations, media) as one JSON file. Import accepts these exports and databases from
          the old seekr version; records that already exist are skipped.
        </p>
        <div className="row">
          <a className="btn" href="/api/export" download>
            <Download /> Export
          </a>
          <Button icon={<Upload />} loading={imp.isPending} onClick={() => fileRef.current?.click()}>
            Import…
          </Button>
          <input
            ref={fileRef}
            type="file"
            accept="application/json,.json"
            hidden
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) imp.mutate(f);
              e.target.value = "";
            }}
          />
        </div>
      </div>
    </Card>
  );
}

function Users({ info }: { info: Info }) {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<User[]>("/auth/users"), enabled: !!info.admin });
  const [nu, setNu] = useState({ username: "", password: "", role: "member" });
  const [pw, setPw] = useState({ current: "", new: "" });
  const onErr = (e: unknown) => toast(errorMessage(e), true);
  const create = useMutation({
    mutationFn: () => api.post("/auth/users", nu),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["users"] });
      setNu({ username: "", password: "", role: "member" });
      toast("User created");
    },
    onError: onErr,
  });
  const del = useMutation({ mutationFn: (id: string) => api.del(`/auth/users/${enc(id)}`), onSuccess: () => qc.invalidateQueries({ queryKey: ["users"] }), onError: onErr });
  const [pwFor, setPwFor] = useState<User | null>(null);
  const [newPw, setNewPw] = useState("");
  const setPassword = useMutation({
    mutationFn: (v: { id: string; password: string }) => api.put(`/auth/users/${enc(v.id)}/password`, { password: v.password }),
    onSuccess: () => {
      setPwFor(null);
      setNewPw("");
      toast("Password set. Their sessions have ended.");
    },
    onError: onErr,
  });
  const reset2fa = useMutation({
    mutationFn: (id: string) => api.del(`/auth/users/${enc(id)}/2fa`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["users"] });
      toast("Two-factor login is off for that user");
    },
    onError: onErr,
  });
  const role = useMutation({
    mutationFn: (v: { id: string; role: string }) => api.put(`/auth/users/${enc(v.id)}/role`, { role: v.role }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["users"] }),
    onError: onErr,
  });
  const isAdmin = !!info.admin;
  const change = useMutation({
    mutationFn: () => api.post("/auth/password", pw),
    onSuccess: () => {
      setPw({ current: "", new: "" });
      toast("Password changed");
    },
    onError: onErr,
  });
  return (
    <Card title={info.admin ? "Users" : "Your account"}>
      <div className="stack">
        {info.admin && <div className="card">
          {users.data?.map((u) => (
            <div key={u.id} className="list-item">
              <strong className="grow">
                {u.username} {u.id === info.user?.id && <Badge>you</Badge>} {u.two_factor && <Badge tone="success">2FA</Badge>}
              </strong>
              <span className="muted small">since {formatDate(u.created_at)}</span>
              {isAdmin ? (
                <select className="select" style={{ width: 120 }} value={u.role} disabled={u.id === info.user?.id} onChange={(e) => role.mutate({ id: u.id, role: e.target.value })}>
                  <option value="admin">Admin</option>
                  <option value="member">Member</option>
                </select>
              ) : (
                <Badge>{u.role}</Badge>
              )}
              {isAdmin && u.id !== info.user?.id && (
                <div className="actions">
                  <Button size="sm" variant="ghost" iconOnly icon={<KeyRound />} title="Set a new password" onClick={() => setPwFor(u)} />
                  {u.two_factor && (
                    <Button
                      size="sm"
                      variant="ghost"
                      iconOnly
                      icon={<ShieldOff />}
                      title="Turn off two-factor login (lost device)"
                      onClick={async () => {
                        if (await confirm({ title: `Turn off two-factor login for ${u.username}?`, body: <p className="muted">They can sign in with the password and set it up again.</p>, confirm: "Turn off", danger: true }))
                          reset2fa.mutate(u.id);
                      }}
                    />
                  )}
                  <Button
                    size="sm"
                    variant="ghost"
                    iconOnly
                    icon={<Trash />}
                    title="Delete user"
                    onClick={async () => {
                      if (await confirm({ title: `Delete user ${u.username}?`, confirm: "Delete", danger: true })) del.mutate(u.id);
                    }}
                  />
                </div>
              )}
            </div>
          ))}
        </div>}
        {pwFor && (
          <Dialog
            title={`New password for ${pwFor.username}`}
            onClose={() => setPwFor(null)}
            footer={
              <Button variant="primary" disabled={newPw.length < 8} loading={setPassword.isPending} onClick={() => setPassword.mutate({ id: pwFor.id, password: newPw })}>
                Set password
              </Button>
            }
          >
            <div className="stack-sm">
              <p className="muted small" style={{ margin: 0 }}>
                Give it to them yourself. Their open sessions end when you set it.
              </p>
              <input className="input" type="password" autoFocus placeholder="New password (min. 8 characters)" value={newPw} onChange={(e) => setNewPw(e.target.value)} autoComplete="new-password" />
            </div>
          </Dialog>
        )}
        <div className="grid-2">
          {isAdmin ? (
          <form
            className="stack-sm"
            onSubmit={(e) => {
              e.preventDefault();
              create.mutate();
            }}
          >
            <h3>Add user</h3>
            <input className="input" placeholder="Username" value={nu.username} onChange={(e) => setNu({ ...nu, username: e.target.value })} autoComplete="off" />
            <input className="input" type="password" placeholder="Password (min. 8 characters)" value={nu.password} onChange={(e) => setNu({ ...nu, password: e.target.value })} autoComplete="new-password" />
            <select className="select" value={nu.role} onChange={(e) => setNu({ ...nu, role: e.target.value })}>
              <option value="member">Member: sees everything except members-only cases they are not in</option>
              <option value="admin">Admin: also manages users, settings and all cases</option>
            </select>
            <div>
              <Button type="submit" disabled={!nu.username || nu.password.length < 8} loading={create.isPending}>
                Add user
              </Button>
            </div>
          </form>
          ) : (
            <div />
          )}
          <form
            className="stack-sm"
            onSubmit={(e) => {
              e.preventDefault();
              change.mutate();
            }}
          >
            <h3>Change your password</h3>
            <input className="input" type="password" placeholder="Current password" value={pw.current} onChange={(e) => setPw({ ...pw, current: e.target.value })} autoComplete="current-password" />
            <input className="input" type="password" placeholder="New password" value={pw.new} onChange={(e) => setPw({ ...pw, new: e.target.value })} autoComplete="new-password" />
            <div>
              <Button type="submit" disabled={!pw.current || pw.new.length < 8} loading={change.isPending}>
                Change password
              </Button>
            </div>
          </form>
        </div>
      </div>
    </Card>
  );
}

const SERVICE_EXAMPLE = `[
  {
    "name": "Example Forum",
    "category": "forum",
    "url": "https://forum.example.com/u/{{pathesc .Username}}",
    "check_url": "https://forum.example.com/u/{{pathesc .Username}}.json",
    "exists": { "status": [200], "json_path": "user.username" },
    "info": {
      "display_name": "json:user.name",
      "bio": "json:user.bio_raw",
      "avatar": "json:user.avatar_url",
      "fields": { "location": "json:user.location" }
    },
    "test": "admin"
  }
]`;

function Services() {
  const services = useServices();
  const qc = useQueryClient();
  const toast = useToast();
  const custom = useQuery({ queryKey: ["services-custom"], queryFn: () => api.get<{ content: string; path: string }>("/services/custom") });
  const [content, setContent] = useState<string | null>(null);
  const [error, setError] = useState("");
  const save = useMutation({
    mutationFn: () => api.put("/services/custom", { content: content ?? "" }),
    onSuccess: () => {
      setError("");
      qc.invalidateQueries({ queryKey: ["services"] });
      qc.invalidateQueries({ queryKey: ["services-custom"] });
      setContent(null);
      toast("Custom services loaded");
    },
    onError: (e) => setError(errorMessage(e)),
  });
  const list = services.data?.services ?? [];
  const text = content ?? custom.data?.content ?? "";
  return (
    <Card title={`Account services (${list.length})`}>
      <div className="stack">
        {Object.entries(
          list.reduce<Record<string, typeof list>>((acc, s) => {
            (acc[s.source || ""] ||= []).push(s);
            return acc;
          }, {}),
        ).map(([source, group]) => (
          <details key={source} open={source === ""}>
            <summary className="small muted" style={{ cursor: "pointer", marginBottom: 6 }}>
              {source === "" ? "seekr and custom" : `From ${source}`} · {group.length}
            </summary>
            <div className="row wrap" style={{ gap: 4 }}>
              {group.map((s) => (
                <Badge key={s.name} tone={s.custom ? "accent" : undefined} title={s.category}>
                  {s.name}
                </Badge>
              ))}
            </div>
          </details>
        ))}
        <div className="stack-sm">
          <h3>Custom services</h3>
          <p className="muted small">
            Add services the username scan should check. They are stored in <code>{custom.data?.path || "services.json"}</code> and override built-in services with the same
            name. Extractors: <code>json:path.to.field</code>, <code>meta:og:image</code>, <code>css:selector@attr</code>, <code>regex:pattern</code>; chain fallbacks with{" "}
            <code>||</code>.
          </p>
          {services.data?.custom_error && <Alert tone="danger">{services.data.custom_error}</Alert>}
          <textarea
            className="textarea"
            spellCheck={false}
            style={{ minHeight: 220, fontFamily: "var(--font-mono)", fontSize: "var(--fs-sm)" }}
            value={text}
            placeholder={SERVICE_EXAMPLE}
            onChange={(e) => setContent(e.target.value)}
          />
          {error && <Alert tone="danger">{error}</Alert>}
          <div className="row">
            <Button variant="primary" disabled={content === null} loading={save.isPending} onClick={() => save.mutate()}>
              Save and reload
            </Button>
            {(text.trim() === "" || text.trim() === "[]") && (
              <Button variant="ghost" onClick={() => setContent(SERVICE_EXAMPLE)}>
                Insert example
              </Button>
            )}
          </div>
        </div>
      </div>
    </Card>
  );
}

interface Config {
  server: { listen: string };
  general: { browser: boolean; data_dir: string };
  auth: { enabled: boolean };
  scan: { workers: number; timeout_seconds: number; proxy: string; user_agent: string; jitter_ms: number };
  capture: { browser_path: string };
}

function ServerConfig() {
  const toast = useToast();
  const q = useQuery({ queryKey: ["config"], queryFn: () => api.get<{ path: string; config: Config; error?: string }>("/config") });
  const [cfg, setCfg] = useState<Config | null>(null);
  useEffect(() => {
    if (q.data) setCfg(q.data.config);
  }, [q.data]);
  const save = useMutation({
    mutationFn: () => api.put("/config", cfg),
    onSuccess: () => toast("Saved. Restart seekr to apply."),
    onError: (e) => toast(errorMessage(e), true),
  });
  if (!cfg) return null;
  const set = <S extends keyof Config, K extends keyof Config[S]>(s: S, k: K, v: Config[S][K]) => setCfg({ ...cfg, [s]: { ...cfg[s], [k]: v } });
  return (
    <Card title="Server">
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate();
        }}
      >
        <p className="muted small">
          Stored in <code>{q.data?.path}</code>. Changes apply after a restart.
        </p>
        {q.data?.error && <Alert tone="danger">{q.data.error}</Alert>}
        <div className="form-grid">
          <Field label="Listen address" hint="Keep 127.0.0.1 unless you enable login.">
            <input className="input" value={cfg.server.listen} onChange={(e) => set("server", "listen", e.target.value)} />
          </Field>
          <Field label="Data directory" hint="Empty = default location.">
            <input className="input" value={cfg.general.data_dir} onChange={(e) => set("general", "data_dir", e.target.value)} />
          </Field>
          <Field label="Parallel checks">
            <input className="input" type="number" min={1} max={64} value={cfg.scan.workers} onChange={(e) => set("scan", "workers", Number(e.target.value))} />
          </Field>
          <Field label="Request timeout (seconds)">
            <input className="input" type="number" min={1} max={120} value={cfg.scan.timeout_seconds} onChange={(e) => set("scan", "timeout_seconds", Number(e.target.value))} />
          </Field>
          <Field label="Proxy" hint="http://, https:// or socks5:// URL for all outgoing requests, e.g. Tor.">
            <input className="input" value={cfg.scan.proxy} placeholder="socks5://127.0.0.1:9050" onChange={(e) => set("scan", "proxy", e.target.value)} />
          </Field>
          <Field label="User agent" hint="Empty = a current browser user agent.">
            <input className="input" value={cfg.scan.user_agent} onChange={(e) => set("scan", "user_agent", e.target.value)} />
          </Field>
          <Field label="Request jitter (ms)" hint="Random delay of up to this long before each request, so lookups look less like a script. 0 = off.">
            <input className="input" type="number" min={0} max={60000} value={cfg.scan.jitter_ms ?? 0} onChange={(e) => set("scan", "jitter_ms", Number(e.target.value))} />
          </Field>
          <Field label="Browser for captures" hint="Chromium or Chrome binary for screenshots and PDF reports. Empty = search the usual locations.">
            <input className="input" value={cfg.capture?.browser_path ?? ""} placeholder="/usr/bin/chromium" onChange={(e) => setCfg({ ...cfg, capture: { browser_path: e.target.value } })} />
          </Field>
        </div>
        <label className="row">
          <input type="checkbox" checked={cfg.general.browser} onChange={(e) => set("general", "browser", e.target.checked)} />
          Open the browser when seekr starts
        </label>
        <label className="row">
          <input type="checkbox" checked={cfg.auth.enabled} onChange={(e) => set("auth", "enabled", e.target.checked)} />
          Require login (create the first user on the next start)
        </label>
        <div>
          <Button type="submit" loading={save.isPending}>
            Save configuration
          </Button>
        </div>
      </form>
    </Card>
  );
}

function UpdateCheck() {
  const [enabled, setEnabled] = useState(false);
  const q = useQuery({
    queryKey: ["update"],
    queryFn: () => api.get<{ current: string; latest: string; url: string; update_available: boolean }>("/update"),
    enabled,
    retry: false,
  });
  return (
    <Card title="Updates">
      <div className="row wrap">
        {!enabled ? (
          <Button onClick={() => setEnabled(true)}>Check for updates</Button>
        ) : q.isLoading ? (
          <Loading label="Checking" />
        ) : q.isError ? (
          <Alert tone="warning">{errorMessage(q.error)}</Alert>
        ) : q.data!.update_available ? (
          <span>
            Version {q.data!.latest} is available. <ExtLink href={q.data!.url}>Release notes</ExtLink>
          </span>
        ) : (
          <span className="muted">You are on the latest release{q.data!.latest ? ` (${q.data!.latest})` : ""}.</span>
        )}
        <span className="muted small">Contacts api.github.com only when you click.</span>
      </div>
    </Card>
  );
}
