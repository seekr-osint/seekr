import { useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Camera, FileDown, FileText, Lock, Pencil, Plus, Trash, X } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { CaseDetail, CaseMember, PersonSummary, TimelineEntry, User } from "../lib/types";
import { formatDate } from "../lib/format";
import { Alert, Avatar, Badge, Button, Card, Empty, Field, Loading, Tabs, useConfirm, useToast } from "../components/ui";
import { KV } from "../components/results";
import { CaptureDialog, EvidenceList } from "../components/evidence";
import { CaseDialog } from "./Cases";
import { FilesPanel } from "../components/files";
import { CaseTasks } from "../components/caseTasks";
import { AssigneeField, statusLabel } from "./Cases";
import { useInfo } from "../App";

type TabId = "overview" | "people" | "timeline" | "evidence" | "files";

export default function CasePage() {
  const { id = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const tab = (params.get("tab") as TabId) || "overview";
  const setTab = (t: TabId) => setParams(t === "overview" ? {} : { tab: t }, { replace: true });
  const q = useQuery({ queryKey: ["case", id], queryFn: () => api.get<CaseDetail>(`/cases/${enc(id)}`) });
  const [editing, setEditing] = useState(false);
  const [capturing, setCapturing] = useState(false);
  const nav = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const onErr = (e: unknown) => toast(errorMessage(e), true);
  const del = useMutation({
    mutationFn: () => api.del(`/cases/${enc(id)}`),
    onSuccess: () => {
      nav("/cases");
      qc.invalidateQueries({ queryKey: ["cases"] });
      toast("Case deleted");
    },
    onError: onErr,
  });
  const purge = useMutation({
    mutationFn: () => api.post<{ deleted_people: number }>(`/cases/${enc(id)}/purge`),
    onSuccess: (r) => {
      nav("/cases");
      qc.invalidateQueries();
      toast(`Case purged, ${r.deleted_people} people deleted`);
    },
    onError: onErr,
  });

  if (q.isLoading) return <Loading />;
  if (q.isError)
    return (
      <div className="page">
        <Alert tone="danger">{errorMessage(q.error)}</Alert>
      </div>
    );
  const d = q.data!;
  const c = d.case;

  const onPurge = async () => {
    if (
      await confirm({
        title: `Purge ${c.name}?`,
        body: (
          <p className="muted">
            Deletes the case, its timeline and captures, and every person who belongs to no other case, with all their data. Use this when the retention period ends. This cannot be
            undone.
          </p>
        ),
        confirm: "Purge",
        danger: true,
      })
    )
      purge.mutate();
  };

  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1 className="row" style={{ gap: 8 }}>
            {c.name}
            <Badge tone={c.status === "open" ? "success" : undefined}>{c.status}</Badge>
            {c.visibility === "members" && (
              <Badge title="Only members and admins see this case">
                <Lock /> members only
              </Badge>
            )}
            {!d.can_edit && <Badge>view only</Badge>}
          </h1>
          {c.description && <p className="subtitle">{c.description}</p>}
        </div>
        <div className="page-actions">
          <a className="btn" href={`/api/cases/${enc(id)}/report.html`} target="_blank" rel="noreferrer" title="Open an HTML report to read or print">
            <FileText /> Report
          </a>
          <a className="btn" href={`/api/cases/${enc(id)}/report.pdf`} title="PDF report (needs a local Chromium-based browser)">
            <FileDown /> PDF
          </a>
          {d.can_edit && (
            <Button icon={<Pencil />} onClick={() => setEditing(true)}>
              Edit
            </Button>
          )}
          {d.can_manage && (
            <Button
              variant="ghost"
              iconOnly
              icon={<Trash />}
              title="Delete case (people stay)"
              onClick={async () => {
                if (await confirm({ title: `Delete ${c.name}?`, body: <p className="muted">The case, its timeline events and captures are deleted. People stay in the database.</p>, confirm: "Delete", danger: true }))
                  del.mutate();
              }}
            />
          )}
        </div>
      </div>

      {d.expired && (
        <div className="notice-bar">
          <span className="grow">
            The retention period of this case ended on <strong>{formatDate(c.retention_until)}</strong>. Purge it unless you have a reason to keep the data.
          </span>
          {d.can_manage && (
            <Button variant="danger" loading={purge.isPending} onClick={onPurge}>
              Purge case
            </Button>
          )}
        </div>
      )}

      <Tabs<TabId>
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "overview", label: "Overview" },
          { id: "people", label: "People", count: d.people.length },
          { id: "timeline", label: "Timeline" },
          { id: "evidence", label: "Evidence", count: d.evidence.length },
          { id: "files", label: "Files" },
        ]}
      />
      <div style={{ marginTop: 20 }}>
        {tab === "files" && <FilesPanel owner="case" id={c.id} canEdit={d.can_edit} />}
        {tab === "overview" && (
          <div className="stack" style={{ gap: 16 }}>
            <CaseWorkflow caseId={c.id} status={c.status} assigneeId={c.assignee_id} assignee={c.assignee} canEdit={d.can_edit} />
            <CaseTasks caseId={c.id} canEdit={d.can_edit} />
          </div>
        )}
        {tab === "overview" && (
          <div className="grid-2">
            <Card title="Scope">
              <KV
                rows={[
                  ["Purpose", c.purpose ? <span style={{ whiteSpace: "pre-wrap" }}>{c.purpose}</span> : <span className="faint">not recorded</span>],
                  ["Legal basis", c.legal_basis ? <span style={{ whiteSpace: "pre-wrap" }}>{c.legal_basis}</span> : <span className="faint">not recorded</span>],
                  ["Retain until", c.retention_until ? formatDate(c.retention_until) : "no limit"],
                  ["Proxy", c.proxy ? <code>{c.proxy}</code> : "global setting"],
                  ["Opened", formatDate(c.created_at)],
                ]}
              />
              {(!c.purpose || !c.legal_basis) && d.can_edit && (
                <div style={{ marginTop: 12 }}>
                  <Alert tone="warning">Record the purpose and legal basis so everyone (and every AI client) working on the case knows its limits.</Alert>
                </div>
              )}
              {d.can_manage && !d.expired && (
                <div style={{ marginTop: 16 }}>
                  <Button variant="ghost" size="sm" icon={<Trash />} onClick={onPurge}>
                    Purge case and its people…
                  </Button>
                </div>
              )}
            </Card>
            <Members caseId={id} members={d.members} visibility={c.visibility} canManage={d.can_manage} />
          </div>
        )}
        {tab === "people" && <CasePeople caseId={id} people={d.people} canEdit={d.can_edit} />}
        {tab === "timeline" && <Timeline caseId={id} people={d.people} canEdit={d.can_edit} />}
        {tab === "evidence" && (
          <Card
            title="Captured pages"
            actions={
              d.can_edit && (
                <Button size="sm" icon={<Camera />} onClick={() => setCapturing(true)}>
                  Capture page
                </Button>
              )
            }
            bodyless
          >
            <EvidenceList items={d.evidence} canEdit={d.can_edit} showPerson />
          </Card>
        )}
      </div>
      {editing && <CaseDialog initial={c} onClose={() => setEditing(false)} onSaved={() => setEditing(false)} />}
      {capturing && <CaptureDialog caseId={id} onClose={() => setCapturing(false)} />}
    </div>
  );
}

function Members({ caseId, members, visibility, canManage }: { caseId: string; members: CaseMember[]; visibility: string; canManage: boolean }) {
  const info = useInfo();
  const qc = useQueryClient();
  const toast = useToast();
  const users = useQuery({ queryKey: ["users"], queryFn: () => api.get<User[]>("/auth/users"), enabled: canManage && !!info.data?.admin && !!info.data?.auth_enabled });
  const [pick, setPick] = useState("");
  const save = useMutation({
    mutationFn: (m: CaseMember[]) => api.put<CaseMember[]>(`/cases/${enc(caseId)}/members`, m),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["case", caseId] }),
    onError: (e) => toast(errorMessage(e), true),
  });
  if (!info.data?.auth_enabled)
    return (
      <Card title="Members">
        <p className="muted">Login is disabled, so everyone with access to seekr sees every case. Enable login in Settings to restrict cases to members.</p>
      </Card>
    );
  const candidates = (users.data ?? []).filter((u) => u.role === "member" && !members.some((m) => m.user_id === u.id));
  return (
    <Card title="Members">
      <div className="stack-sm">
        <p className="muted small">
          {visibility === "members"
            ? "Only these users (plus admins and the creator) can see this case and the people that belong only to it."
            : "Everyone can see this case. Switch visibility to members only to restrict it."}
        </p>
        {members.length === 0 && <p className="faint">No members.</p>}
        {members.map((m) => (
          <div key={m.user_id} className="row">
            <strong className="grow">{m.username}</strong>
            {canManage ? (
              <>
                <select
                  className="select"
                  style={{ width: 120 }}
                  value={m.role}
                  onChange={(e) => save.mutate(members.map((x) => (x.user_id === m.user_id ? { ...x, role: e.target.value as CaseMember["role"] } : x)))}
                >
                  <option value="editor">editor</option>
                  <option value="viewer">viewer</option>
                </select>
                <Button size="sm" variant="ghost" iconOnly icon={<X />} title="Remove" onClick={() => save.mutate(members.filter((x) => x.user_id !== m.user_id))} />
              </>
            ) : (
              <Badge>{m.role}</Badge>
            )}
          </div>
        ))}
        {canManage && info.data?.admin && candidates.length > 0 && (
          <div className="row">
            <select className="select" value={pick} onChange={(e) => setPick(e.target.value)}>
              <option value="">Add member…</option>
              {candidates.map((u) => (
                <option key={u.id} value={u.id}>
                  {u.username}
                </option>
              ))}
            </select>
            <Button
              disabled={!pick}
              onClick={() => {
                save.mutate([...members, { user_id: pick, username: "", role: "editor" }]);
                setPick("");
              }}
            >
              Add
            </Button>
          </div>
        )}
      </div>
    </Card>
  );
}

function CasePeople({ caseId, people, canEdit }: { caseId: string; people: PersonSummary[]; canEdit: boolean }) {
  const all = useQuery({ queryKey: ["people", "", "", ""], queryFn: () => api.get<PersonSummary[]>("/people?q=&kind=&tag=") });
  const [pick, setPick] = useState("");
  const qc = useQueryClient();
  const toast = useToast();
  const mut = useMutation({
    mutationFn: ({ pid, add }: { pid: string; add: boolean }) => (add ? api.put(`/cases/${enc(caseId)}/people/${enc(pid)}`, {}) : api.del(`/cases/${enc(caseId)}/people/${enc(pid)}`)),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["case", caseId] });
      qc.invalidateQueries({ queryKey: ["cases"] });
      qc.invalidateQueries({ queryKey: ["person-cases"] });
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const available = (all.data ?? []).filter((p) => !people.some((x) => x.id === p.id));
  return (
    <Card
      title="People in this case"
      actions={
        canEdit && (
          <div className="row">
            <select className="select" style={{ width: 220 }} value={pick} onChange={(e) => setPick(e.target.value)}>
              <option value="">Add a person…</option>
              {available.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <Button
              size="sm"
              icon={<Plus />}
              disabled={!pick}
              onClick={() => {
                mut.mutate({ pid: pick, add: true });
                setPick("");
              }}
            >
              Add
            </Button>
          </div>
        )
      }
      bodyless
    >
      {people.length === 0 ? (
        <Empty title="No people in this case yet" />
      ) : (
        <div className="list">
          {people.map((p) => (
            <div key={p.id} className="list-item">
              <Avatar name={p.name} mediaId={p.avatar_id || undefined} />
              <Link to={`/people/${p.id}`} className="grow">
                <strong>{p.name}</strong>
                {p.summary && <div className="small muted">{p.summary}</div>}
              </Link>
              {p.kind === "sockpuppet" && <Badge tone="warning">sock puppet</Badge>}
              <span className="small muted">
                {p.item_count} identifiers · {p.account_count} accounts
              </span>
              {canEdit && <Button size="sm" variant="ghost" iconOnly icon={<X />} title="Remove from case" onClick={() => mut.mutate({ pid: p.id, add: false })} />}
            </div>
          ))}
        </div>
      )}
    </Card>
  );
}

const KIND_LABEL: Record<string, string> = {
  event: "Event",
  identifier: "Identifier",
  account: "Account",
  snapshot: "Profile change",
  membership: "Organization",
  evidence: "Capture",
};

function Timeline({ caseId, people, canEdit }: { caseId: string; people: PersonSummary[]; canEdit: boolean }) {
  const q = useQuery({ queryKey: ["case", caseId, "timeline"], queryFn: () => api.get<TimelineEntry[]>(`/cases/${enc(caseId)}/timeline`) });
  const [ev, setEv] = useState({ date: new Date().toISOString().slice(0, 10), title: "", detail: "", person_id: "" });
  const [filter, setFilter] = useState("");
  const qc = useQueryClient();
  const toast = useToast();
  const add = useMutation({
    mutationFn: () => api.post(`/cases/${enc(caseId)}/events`, ev),
    onSuccess: () => {
      setEv({ ...ev, title: "", detail: "" });
      qc.invalidateQueries({ queryKey: ["case", caseId, "timeline"] });
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const del = useMutation({
    mutationFn: (eid: string) => api.del(`/cases/${enc(caseId)}/events/${enc(eid)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["case", caseId, "timeline"] }),
  });
  const entries = (q.data ?? []).filter((e) => !filter || e.kind === filter);
  return (
    <div className="stack">
      {canEdit && (
        <Card title="Add event">
          <form
            className="row wrap"
            onSubmit={(e) => {
              e.preventDefault();
              if (ev.title.trim()) add.mutate();
            }}
          >
            <input className="input" type="date" style={{ width: 160 }} value={ev.date} onChange={(e) => setEv({ ...ev, date: e.target.value })} />
            <input className="input" style={{ flex: "1 1 220px" }} placeholder="What happened" value={ev.title} onChange={(e) => setEv({ ...ev, title: e.target.value })} />
            <input className="input" style={{ flex: "1 1 220px" }} placeholder="Details (optional)" value={ev.detail} onChange={(e) => setEv({ ...ev, detail: e.target.value })} />
            <select className="select" style={{ width: 180 }} value={ev.person_id} onChange={(e) => setEv({ ...ev, person_id: e.target.value })}>
              <option value="">No person</option>
              {people.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <Button type="submit" disabled={!ev.title.trim()} loading={add.isPending}>
              Add
            </Button>
          </form>
        </Card>
      )}
      <Card
        title="Timeline"
        actions={
          <select className="select" style={{ width: 170 }} value={filter} onChange={(e) => setFilter(e.target.value)}>
            <option value="">All entries</option>
            {Object.entries(KIND_LABEL).map(([k, v]) => (
              <option key={k} value={k}>
                {v}
              </option>
            ))}
          </select>
        }
      >
        {q.isLoading ? (
          <Loading />
        ) : entries.length === 0 ? (
          <Empty title="Nothing dated yet">Identifiers with start dates, accounts, profile changes, captures and your own events appear here.</Empty>
        ) : (
          <ul className="timeline">
            {entries.map((e, i) => (
              <li key={i}>
                <span className="date">{e.date.slice(0, 10)}</span>
                <span className={`dot k-${e.kind}`} />
                <div>
                  <div className="row wrap" style={{ gap: 6 }}>
                    <strong>{e.title}</strong>
                    <Badge>{KIND_LABEL[e.kind] ?? e.kind}</Badge>
                    {e.person_name && (
                      <Link className="small" to={`/people/${e.person_id}`}>
                        {e.person_name}
                      </Link>
                    )}
                    {e.kind === "event" && canEdit && (
                      <Button size="sm" variant="ghost" iconOnly icon={<X />} title="Delete event" onClick={() => del.mutate(e.ref_id)} />
                    )}
                  </div>
                  {e.detail && <div className="small muted" style={{ whiteSpace: "pre-wrap" }}>{e.detail}</div>}
                  {e.url && (
                    <a className="small" href={e.url} target="_blank" rel="noreferrer noopener">
                      {e.url}
                    </a>
                  )}
                </div>
              </li>
            ))}
          </ul>
        )}
      </Card>
    </div>
  );
}


/** Status and assignee of a case, changed here by the people working on it. */
function CaseWorkflow({ caseId, status, assigneeId, assignee, canEdit }: { caseId: string; status: string; assigneeId: string; assignee: string; canEdit: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const save = useMutation({
    mutationFn: (body: Record<string, string>) => api.put(`/cases/${enc(caseId)}`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["case", caseId] });
      qc.invalidateQueries({ queryKey: ["cases"] });
      toast("Saved");
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Card title="Workflow">
      {canEdit ? (
        <div className="grid-2">
          <Field label="Status">
            <select className="select" value={status} onChange={(e) => save.mutate({ status: e.target.value })} disabled={save.isPending}>
              <option value="open">Open</option>
              <option value="on_hold">On hold: waiting for something</option>
              <option value="closed">Closed</option>
            </select>
          </Field>
          <AssigneeField value={assigneeId} onChange={(v) => save.mutate({ assignee_id: v })} />
        </div>
      ) : (
        <KV rows={[["Status", statusLabel(status)], ["Assignee", assigneeId ? <strong>{assignee}</strong> : <span className="faint">nobody</span>]]} />
      )}
    </Card>
  );
}
