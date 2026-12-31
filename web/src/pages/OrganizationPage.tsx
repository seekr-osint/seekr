import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Pencil, Plus, Trash } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { MembershipView, Organization } from "../lib/types";
import { formatDate } from "../lib/format";
import { Alert, Badge, Button, Card, Empty, ExtLink, Field, Loading, TagInput, useConfirm, useToast } from "../components/ui";
import { MembershipDialog } from "./person/RelationsTab";
import { ORG_KINDS } from "./Organizations";

export default function OrganizationPage() {
  const { id = "" } = useParams();
  const nav = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [editing, setEditing] = useState(false);
  const [adding, setAdding] = useState(false);
  const q = useQuery({
    queryKey: ["organization", id],
    queryFn: () => api.get<{ organization: Organization; members: MembershipView[] }>(`/organizations/${enc(id)}`),
  });
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ["organization", id] });
    qc.invalidateQueries({ queryKey: ["organizations"] });
    qc.invalidateQueries({ queryKey: ["person"] });
    qc.invalidateQueries({ queryKey: ["graph"] });
  };
  const onErr = (e: unknown) => toast(errorMessage(e), true);
  const del = useMutation({
    mutationFn: () => api.del(`/organizations/${enc(id)}`),
    onSuccess: () => {
      refresh();
      nav("/organizations");
    },
    onError: onErr,
  });
  const delMember = useMutation({ mutationFn: (mid: string) => api.del(`/memberships/${enc(mid)}`), onSuccess: refresh, onError: onErr });

  if (q.isLoading) return <Loading />;
  if (q.isError)
    return (
      <div className="page">
        <Alert tone="danger">{errorMessage(q.error)}</Alert>
      </div>
    );
  const { organization: o, members } = q.data!;

  return (
    <div className="page">
      <div className="page-header">
        <div>
          <div className="small muted">
            <Link to="/organizations">Organizations</Link>
          </div>
          <h1>{o.name}</h1>
          <p className="subtitle">{[o.kind, o.location].filter(Boolean).join(" · ")}</p>
          {o.tags.length > 0 && (
            <div className="row wrap" style={{ gap: 4, marginTop: 6 }}>
              {o.tags.map((t) => (
                <Badge key={t}>{t}</Badge>
              ))}
            </div>
          )}
        </div>
        <div className="page-actions">
          <Button
            variant="ghost"
            iconOnly
            icon={<Trash />}
            title="Delete organization"
            onClick={async () => {
              if (await confirm({ title: `Delete ${o.name}?`, body: <p className="muted">Memberships are removed; the people stay.</p>, confirm: "Delete", danger: true })) del.mutate();
            }}
          />
        </div>
      </div>
      <div className="grid-2">
        <Card title="Details" actions={!editing && <Button size="sm" variant="ghost" icon={<Pencil />} onClick={() => setEditing(true)}>Edit</Button>}>
          {editing ? (
            <OrgForm org={o} onDone={() => setEditing(false)} onSaved={refresh} />
          ) : (
            <dl className="kv">
              <dt>Type</dt>
              <dd>{o.kind || <span className="faint">—</span>}</dd>
              <dt>Website</dt>
              <dd>{o.website ? <ExtLink href={o.website} /> : <span className="faint">—</span>}</dd>
              <dt>Location</dt>
              <dd>{o.location || <span className="faint">—</span>}</dd>
              <dt>Description</dt>
              <dd>{o.description || <span className="faint">—</span>}</dd>
              <dt>Notes</dt>
              <dd style={{ whiteSpace: "pre-wrap" }}>{o.notes || <span className="faint">—</span>}</dd>
            </dl>
          )}
        </Card>
        <Card title={`Members (${members.length})`} actions={<Button size="sm" icon={<Plus />} onClick={() => setAdding(true)}>Add</Button>} bodyless>
          {members.length === 0 ? (
            <Empty title="No members">Add people who work, study or take part here.</Empty>
          ) : (
            members.map((m) => (
              <div key={m.id} className="list-item">
                <div className="grow">
                  <Link to={`/people/${m.person_id}`}>
                    <strong>{m.person_name}</strong>
                  </Link>
                  <div className="small muted">
                    {m.role || "member"}
                    {(m.start_date || m.end_date) && ` · ${formatDate(m.start_date) || "?"} – ${m.end_date ? formatDate(m.end_date) : "present"}`}
                  </div>
                </div>
                <div className="actions">
                  <Button size="sm" variant="ghost" iconOnly icon={<Trash />} title="Remove" onClick={() => delMember.mutate(m.id)} />
                </div>
              </div>
            ))
          )}
        </Card>
      </div>
      {adding && <MembershipDialog orgId={id} onClose={() => setAdding(false)} onDone={refresh} />}
    </div>
  );
}

function OrgForm({ org, onDone, onSaved }: { org: Organization; onDone: () => void; onSaved: () => void }) {
  const [o, setO] = useState(org);
  useEffect(() => setO(org), [org]);
  const toast = useToast();
  const set = <K extends keyof Organization>(k: K, v: Organization[K]) => setO((x) => ({ ...x, [k]: v }));
  const save = useMutation({
    mutationFn: () => api.put(`/organizations/${enc(org.id)}`, o),
    onSuccess: () => {
      onSaved();
      onDone();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <form
      className="stack"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <div className="form-grid">
        <Field label="Name">
          <input className="input" value={o.name} onChange={(e) => set("name", e.target.value)} />
        </Field>
        <Field label="Type">
          <select className="select" value={o.kind} onChange={(e) => set("kind", e.target.value)}>
            {[...new Set(["", ...ORG_KINDS, o.kind])].map((k) => (
              <option key={k} value={k}>
                {k || "—"}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Website">
          <input className="input" value={o.website} onChange={(e) => set("website", e.target.value)} />
        </Field>
        <Field label="Location">
          <input className="input" value={o.location} onChange={(e) => set("location", e.target.value)} />
        </Field>
        <Field label="Description" className="span-all">
          <input className="input" value={o.description} onChange={(e) => set("description", e.target.value)} />
        </Field>
        <Field label="Tags" className="span-all">
          <TagInput value={o.tags} onChange={(v) => set("tags", v)} />
        </Field>
        <Field label="Notes" className="span-all">
          <textarea className="textarea" value={o.notes} onChange={(e) => set("notes", e.target.value)} />
        </Field>
      </div>
      <div className="row">
        <Button type="submit" variant="primary" loading={save.isPending} disabled={!o.name.trim()}>
          Save
        </Button>
        <Button type="button" onClick={onDone}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
