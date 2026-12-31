import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Briefcase, Lock, Plus } from "lucide-react";
import { api, errorMessage } from "../lib/api";
import type { Case, UserName } from "../lib/types";
import { formatDate, relativeTime } from "../lib/format";
import { Alert, Badge, Button, Dialog, Empty, Field, Loading, Segmented, useToast } from "../components/ui";

export function useCases(status = "", assignee = "") {
  const q = new URLSearchParams();
  if (status) q.set("status", status);
  if (assignee) q.set("assignee", assignee);
  const qs = q.toString();
  return useQuery({ queryKey: ["cases", status, assignee], queryFn: () => api.get<Case[]>(`/cases${qs ? `?${qs}` : ""}`) });
}

export function useUserNames() {
  return useQuery({ queryKey: ["user-names"], queryFn: () => api.get<UserName[]>("/users") });
}

const STATUS_FILTERS: { id: string; label: string }[] = [
  { id: "active", label: "Active" },
  { id: "open", label: "Open" },
  { id: "on_hold", label: "On hold" },
  { id: "closed", label: "Closed" },
  { id: "", label: "All" },
];

export function statusLabel(s: string) {
  return s === "on_hold" ? "on hold" : s;
}

export default function Cases() {
  const nav = useNavigate();
  const [status, setStatus] = useState("active");
  const [assignee, setAssignee] = useState("");
  const cases = useCases(status, assignee);
  const users = useUserNames();
  const [creating, setCreating] = useState(false);
  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1>Cases</h1>
          <p className="subtitle">Investigations with their purpose, people, timeline, evidence and reports.</p>
        </div>
        <div className="page-actions">
          <Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)}>
            New case
          </Button>
        </div>
      </div>
      <div className="row" style={{ gap: 8, marginBottom: 12, flexWrap: "wrap" }}>
        <select className="select" style={{ width: 160 }} value={status} onChange={(e) => setStatus(e.target.value)} aria-label="Status">
          {STATUS_FILTERS.map((f) => (
            <option key={f.id} value={f.id}>
              {f.label}
            </option>
          ))}
        </select>
        <select className="select" style={{ width: 200 }} value={assignee} onChange={(e) => setAssignee(e.target.value)} aria-label="Assignee">
          <option value="">Anyone</option>
          <option value="me">Assigned to me</option>
          <option value="none">Unassigned</option>
          {users.data?.map((u) => (
            <option key={u.id} value={u.id}>
              {u.username}
            </option>
          ))}
        </select>
      </div>
      <div className="card">
        {cases.isLoading ? (
          <Loading />
        ) : cases.isError ? (
          <div className="card-body">
            <Alert tone="danger">{errorMessage(cases.error)}</Alert>
          </div>
        ) : cases.data!.length === 0 ? (
          <Empty icon={<Briefcase />} title="No cases yet">
            <p>A case groups the people of one investigation and records why and on what legal basis you collect data.</p>
            <Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)} style={{ marginTop: 12 }}>
              New case
            </Button>
          </Empty>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Case</th>
                  <th>Status</th>
                  <th>Assignee</th>
                  <th style={{ textAlign: "right" }}>People</th>
                  <th style={{ textAlign: "right" }}>Captures</th>
                  <th>Retain until</th>
                  <th>Updated</th>
                </tr>
              </thead>
              <tbody>
                {cases.data!.map((c) => {
                  const expired = c.retention_until && new Date(c.retention_until + "T23:59:59") < new Date();
                  return (
                    <tr key={c.id} className="clickable" onClick={() => nav(`/cases/${c.id}`)}>
                      <td>
                        <div className="row" style={{ gap: 6 }}>
                          <strong>{c.name}</strong>
                          {c.visibility === "members" && (
                            <span title="Members only">
                              <Lock size={13} />
                            </span>
                          )}
                        </div>
                        {c.purpose && <div className="small muted truncate" style={{ maxWidth: 460 }}>{c.purpose}</div>}
                      </td>
                      <td>
                        <Badge tone={c.status === "open" ? "success" : c.status === "on_hold" ? "warning" : undefined}>{statusLabel(c.status)}</Badge>
                      </td>
                      <td className="muted">{c.assignee || <span className="faint">—</span>}</td>
                      <td style={{ textAlign: "right" }}>{c.people_count}</td>
                      <td style={{ textAlign: "right" }}>{c.evidence_count}</td>
                      <td className="nowrap">{c.retention_until ? <span className={expired ? "danger-text" : ""}>{formatDate(c.retention_until)}</span> : <span className="faint">—</span>}</td>
                      <td className="muted nowrap">{relativeTime(c.updated_at)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </div>
      {creating && <CaseDialog onClose={() => setCreating(false)} onSaved={(c) => nav(`/cases/${c.id}`)} />}
    </div>
  );
}

export function CaseDialog({ initial, onClose, onSaved }: { initial?: Case; onClose: () => void; onSaved: (c: Case) => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [c, setC] = useState<Partial<Case>>(initial ?? { name: "", status: "open", visibility: "everyone", purpose: "", legal_basis: "", description: "", proxy: "", retention_until: "" });
  const set = <K extends keyof Case>(k: K, v: Case[K]) => setC({ ...c, [k]: v });
  const save = useMutation({
    mutationFn: () => (initial ? api.put<Case>(`/cases/${initial.id}`, c) : api.post<Case>("/cases", c)),
    onSuccess: (saved) => {
      qc.invalidateQueries({ queryKey: ["cases"] });
      qc.invalidateQueries({ queryKey: ["case", saved.id] });
      toast(initial ? "Case saved" : "Case created");
      onSaved(saved);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Dialog
      title={initial ? "Edit case" : "New case"}
      onClose={onClose}
      wide
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={save.isPending} disabled={!c.name?.trim()} onClick={() => save.mutate()}>
            {initial ? "Save" : "Create"}
          </Button>
        </>
      }
    >
      <div className="stack">
        <div className="form-grid">
          <Field label="Name">
            <input className="input" value={c.name} onChange={(e) => set("name", e.target.value)} autoFocus />
          </Field>
          {initial && (
            <Field label="Status">
              <Segmented<Case["status"]>
                value={c.status as Case["status"]}
                onChange={(v) => set("status", v)}
                options={[
                  { id: "open", label: "Open" },
                  { id: "on_hold", label: "On hold" },
                  { id: "closed", label: "Closed" },
                ]}
              />
            </Field>
          )}
          <AssigneeField value={c.assignee_id ?? ""} onChange={(v) => set("assignee_id", v)} />
        </div>
        <Field label="Description">
          <textarea className="textarea" rows={2} value={c.description} onChange={(e) => set("description", e.target.value)} />
        </Field>
        <div className="form-grid">
          <Field label="Purpose" hint="What the investigation is for. Shown to everyone working on the case and to AI clients.">
            <textarea className="textarea" rows={3} value={c.purpose} onChange={(e) => set("purpose", e.target.value)} />
          </Field>
          <Field label="Legal basis" hint="E.g. client contract, legitimate interest assessment, court order, consent.">
            <textarea className="textarea" rows={3} value={c.legal_basis} onChange={(e) => set("legal_basis", e.target.value)} />
          </Field>
        </div>
        <div className="form-grid">
          <Field label="Visibility" hint="Members-only cases and their people are hidden from other non-admin users.">
            <Segmented<Case["visibility"]>
              value={c.visibility as Case["visibility"]}
              onChange={(v) => set("visibility", v)}
              options={[
                { id: "everyone", label: "Everyone" },
                { id: "members", label: "Members only" },
              ]}
            />
          </Field>
          <Field label="Retain data until" hint="After this date seekr reminds you to purge the case.">
            <input className="input" type="date" value={c.retention_until} onChange={(e) => set("retention_until", e.target.value)} />
          </Field>
        </div>
        <Field label="Proxy for this case" hint="Lookups, scans and captures about people in this case go through this proxy, e.g. Tor (socks5://127.0.0.1:9050). Empty = the global setting.">
          <input className="input" value={c.proxy} placeholder="socks5://127.0.0.1:9050" onChange={(e) => set("proxy", e.target.value)} />
        </Field>
      </div>
    </Dialog>
  );
}

/** Pick the user responsible for a case. Hidden when there are no accounts (authentication off). */
export function AssigneeField({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const users = useUserNames();
  if (!users.data || users.data.length === 0) return null;
  return (
    <Field label="Assignee" hint="The person responsible for this case.">
      <select className="select" value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">Nobody</option>
        {users.data.map((u) => (
          <option key={u.id} value={u.id}>
            {u.username}
          </option>
        ))}
      </select>
    </Field>
  );
}
