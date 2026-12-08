import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bell, CheckCheck, Eye, Play, Plus, Trash } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { AlertT, Monitor, PersonSummary } from "../lib/types";
import { formatDateTime, relativeTime } from "../lib/format";
import { Alert, Badge, Button, Card, Dialog, Empty, Field, Loading, Segmented, useConfirm, useToast } from "../components/ui";

export const MONITOR_KINDS: { id: Monitor["kind"]; label: string; target: string; placeholder: string }[] = [
  { id: "username", label: "Username", target: "Username", placeholder: "janedoe" },
  { id: "domain", label: "Domain", target: "Domain", placeholder: "example.com" },
  { id: "telegram", label: "Telegram channel", target: "Channel", placeholder: "durov" },
  { id: "wayback", label: "Wayback snapshots", target: "URL", placeholder: "https://example.com/about" },
];

const KIND_DESC: Record<string, string> = {
  account: "Profile changes (name, bio, picture) or deletion",
  username: "New accounts with this username on any service",
  domain: "DNS and registration changes",
  telegram: "New posts",
  wayback: "New archived snapshots",
};

export function useAlertsRefresh() {
  const qc = useQueryClient();
  return () => {
    qc.invalidateQueries({ queryKey: ["alerts"] });
    qc.invalidateQueries({ queryKey: ["info"] });
  };
}

export default function Alerts() {
  const [view, setView] = useState<"unread" | "all">("unread");
  const alerts = useQuery({ queryKey: ["alerts", view], queryFn: () => api.get<AlertT[]>(`/alerts?limit=200${view === "unread" ? "&unread=1" : ""}`) });
  const monitors = useQuery({ queryKey: ["monitors"], queryFn: () => api.get<Monitor[]>("/monitors") });
  const [creating, setCreating] = useState(false);
  const refresh = useAlertsRefresh();
  const read = useMutation({ mutationFn: (ids: string[]) => api.post("/alerts/read", { ids }), onSuccess: refresh });
  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1>Alerts &amp; monitors</h1>
          <p className="subtitle">Monitors re-check accounts, usernames, domains and channels on a schedule and raise an alert when something changes.</p>
        </div>
        <div className="page-actions">
          <Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)}>
            New monitor
          </Button>
        </div>
      </div>
      <div className="stack">
        <Card
          title="Alerts"
          actions={
            <>
              <Segmented
                value={view}
                onChange={setView}
                options={[
                  { id: "unread", label: "Unread" },
                  { id: "all", label: "All" },
                ]}
              />
              <Button size="sm" icon={<CheckCheck />} disabled={!alerts.data?.some((a) => !a.read)} onClick={() => read.mutate([])}>
                Mark all read
              </Button>
            </>
          }
          bodyless
        >
          {alerts.isLoading ? (
            <Loading />
          ) : alerts.data!.length === 0 ? (
            <Empty icon={<Bell />} title={view === "unread" ? "No unread alerts" : "No alerts yet"} />
          ) : (
            <div className="list">
              {alerts.data!.map((a) => (
                <div key={a.id} className="list-item" style={{ alignItems: "flex-start" }}>
                  <div className="grow" style={{ minWidth: 0 }}>
                    <div className="row wrap" style={{ gap: 6 }}>
                      <strong style={{ fontWeight: a.read ? 500 : 650 }}>{a.title}</strong>
                      {!a.read && <Badge tone="accent">new</Badge>}
                      {a.person_name && (
                        <Link className="small" to={`/people/${a.person_id}`}>
                          {a.person_name}
                        </Link>
                      )}
                    </div>
                    {a.detail && <div className="small muted" style={{ whiteSpace: "pre-wrap" }}>{a.detail}</div>}
                    <div className="small faint">
                      {formatDateTime(a.created_at)}
                      {a.url && (
                        <>
                          {" · "}
                          <a href={a.url} target="_blank" rel="noreferrer noopener">
                            open
                          </a>
                        </>
                      )}
                    </div>
                  </div>
                  {!a.read && <Button size="sm" variant="ghost" iconOnly icon={<Eye />} title="Mark read" onClick={() => read.mutate([a.id])} />}
                </div>
              ))}
            </div>
          )}
        </Card>
        <MonitorList monitors={monitors.data} loading={monitors.isLoading} />
      </div>
      {creating && <MonitorDialog onClose={() => setCreating(false)} />}
    </div>
  );
}

export function MonitorList({ monitors, loading, compact }: { monitors?: Monitor[]; loading?: boolean; compact?: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const refresh = useAlertsRefresh();
  const onErr = (e: unknown) => toast(errorMessage(e), true);
  const update = useMutation({
    mutationFn: (m: Partial<Monitor> & { id: string }) => api.put(`/monitors/${enc(m.id)}`, m),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["monitors"] }),
    onError: onErr,
  });
  const run = useMutation({
    mutationFn: (id: string) => api.post<{ monitor: Monitor; alerts: AlertT[] }>(`/monitors/${enc(id)}/run`),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: ["monitors"] });
      refresh();
      if (r.monitor.last_error) toast(r.monitor.last_error, true);
      else toast(r.alerts.length ? `${r.alerts.length} change(s) found` : "No changes");
    },
    onError: onErr,
  });
  const del = useMutation({ mutationFn: (id: string) => api.del(`/monitors/${enc(id)}`), onSuccess: () => qc.invalidateQueries({ queryKey: ["monitors"] }), onError: onErr });
  const body =
    loading ? (
      <Loading />
    ) : !monitors || monitors.length === 0 ? (
      <Empty title="No monitors">{compact ? "Watch accounts from the accounts tab or add a monitor here." : "Add a monitor to be notified about changes."}</Empty>
    ) : (
      <div className="table-wrap">
        <table className="table">
          <thead>
            <tr>
              <th>Monitor</th>
              {!compact && <th>Person</th>}
              <th>Every</th>
              <th>Last check</th>
              <th>On</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {monitors.map((m) => (
              <tr key={m.id}>
                <td>
                  <strong>{m.label}</strong>
                  <div className="small muted">{KIND_DESC[m.kind]}</div>
                  {m.last_error && <div className="small danger-text">{m.last_error}</div>}
                </td>
                {!compact && <td>{m.person_name ? <Link to={`/people/${m.person_id}`}>{m.person_name}</Link> : <span className="faint">—</span>}</td>}
                <td className="nowrap">
                  <select className="select" style={{ width: 110 }} value={m.interval_hours} onChange={(e) => update.mutate({ id: m.id, interval_hours: Number(e.target.value) })}>
                    {[1, 6, 12, 24, 72, 168].map((h) => (
                      <option key={h} value={h}>
                        {h < 24 ? `${h} h` : h === 168 ? "week" : `${h / 24} d`}
                      </option>
                    ))}
                  </select>
                </td>
                <td className="muted nowrap">{m.last_run ? relativeTime(m.last_run) : "never"}</td>
                <td>
                  <input type="checkbox" checked={m.enabled} onChange={(e) => update.mutate({ id: m.id, enabled: e.target.checked })} aria-label="Enabled" />
                </td>
                <td className="nowrap" style={{ textAlign: "right" }}>
                  <Button size="sm" variant="ghost" iconOnly icon={<Play />} title="Check now" loading={run.isPending && run.variables === m.id} onClick={() => run.mutate(m.id)} />
                  <Button
                    size="sm"
                    variant="ghost"
                    iconOnly
                    icon={<Trash />}
                    title="Delete monitor"
                    onClick={async () => {
                      if (await confirm({ title: `Delete monitor ${m.label}?`, confirm: "Delete", danger: true })) del.mutate(m.id);
                    }}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  return (
    <Card title="Monitors" bodyless>
      {body}
    </Card>
  );
}

export function MonitorDialog({ onClose, initial }: { onClose: () => void; initial?: Partial<Monitor> }) {
  const [kind, setKind] = useState<Monitor["kind"]>(initial?.kind ?? "username");
  const [target, setTarget] = useState(initial?.target ?? "");
  const [label, setLabel] = useState(initial?.label ?? "");
  const [personId, setPersonId] = useState(initial?.person_id ?? "");
  const [interval, setInterval] = useState(24);
  const people = useQuery({ queryKey: ["people", "", "", ""], queryFn: () => api.get<PersonSummary[]>("/people?q=&kind=&tag=") });
  const qc = useQueryClient();
  const toast = useToast();
  const create = useMutation({
    mutationFn: () => api.post<Monitor>("/monitors", { kind, target: target.trim(), label, person_id: personId, interval_hours: interval, enabled: true }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["monitors"] });
      toast("Monitor created; the first check records the current state");
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const k = MONITOR_KINDS.find((x) => x.id === kind);
  return (
    <Dialog
      title="New monitor"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!target.trim()} loading={create.isPending} onClick={() => create.mutate()}>
            Create
          </Button>
        </>
      }
    >
      <div className="stack">
        {kind === "account" ? (
          <Alert>Watching account {label || target}.</Alert>
        ) : (
          <>
            <Field label="Watch">
              <select className="select" value={kind} onChange={(e) => setKind(e.target.value as Monitor["kind"])}>
                {MONITOR_KINDS.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.label} — {KIND_DESC[m.id]}
                  </option>
                ))}
              </select>
            </Field>
            <Field label={k?.target ?? "Target"}>
              <input className="input" value={target} placeholder={k?.placeholder} onChange={(e) => setTarget(e.target.value)} autoFocus />
            </Field>
            <Field label="Label" hint="Optional.">
              <input className="input" value={label} onChange={(e) => setLabel(e.target.value)} />
            </Field>
            <Field label="Person" hint="Optional. New accounts of a username monitor are added to this person as found.">
              <select className="select" value={personId} onChange={(e) => setPersonId(e.target.value)}>
                <option value="">None</option>
                {people.data?.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </Field>
          </>
        )}
        <Field label="Check every">
          <select className="select" value={interval} onChange={(e) => setInterval(Number(e.target.value))}>
            {[1, 6, 12, 24, 72, 168].map((h) => (
              <option key={h} value={h}>
                {h < 24 ? `${h} hours` : h === 168 ? "week" : `${h / 24} day(s)`}
              </option>
            ))}
          </select>
        </Field>
        <p className="small muted">Monitors run while seekr is running. Notifications go to the webhook and email configured in Settings.</p>
      </div>
    </Dialog>
  );
}
