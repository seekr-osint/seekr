import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, ArrowRight, Plus, Trash } from "lucide-react";
import { api, enc, errorMessage } from "../../lib/api";
import type { Organization, PersonDetail, PersonSummary } from "../../lib/types";
import { formatDate } from "../../lib/format";
import { Button, Card, Dialog, Empty, Field, useConfirm, useToast } from "../../components/ui";
import { useInfo } from "../../App";
import { useRefreshPerson } from "./PersonPage";
import { PossibleLinks } from "./automation";
import { SuggestedPeople } from "./SuggestedPeople";

export function RelationsTab({ person }: { person: PersonDetail }) {
  const [addRel, setAddRel] = useState(false);
  const [addOrg, setAddOrg] = useState(false);
  const refresh = useRefreshPerson(person.id);
  const toast = useToast();
  const confirm = useConfirm();
  const onErr = (e: unknown) => toast(errorMessage(e), true);
  const delRel = useMutation({ mutationFn: (id: string) => api.del(`/relations/${enc(id)}`), onSuccess: refresh, onError: onErr });
  const delMem = useMutation({ mutationFn: (id: string) => api.del(`/memberships/${enc(id)}`), onSuccess: refresh, onError: onErr });

  return (
    <div className="grid-2">
      {!!person.person_suggestions?.length && (
        <div style={{ gridColumn: "1 / -1" }}>
          <SuggestedPeople person={person} />
        </div>
      )}
      <Card title="People" actions={<Button size="sm" icon={<Plus />} onClick={() => setAddRel(true)}>Add</Button>} bodyless>
        {person.relations.length === 0 ? (
          <Empty title="No relations">Link family, friends, colleagues or other identities of the same person.</Empty>
        ) : (
          person.relations.map((r) => (
            <div key={r.id} className="list-item">
              <span className="faint" title={r.outgoing ? `${person.name} → ${r.other_name}` : `${r.other_name} → ${person.name}`}>
                {r.outgoing ? <ArrowRight size={14} /> : <ArrowLeft size={14} />}
              </span>
              <div className="grow">
                <Link to={`/people/${r.other_id}`}>
                  <strong>{r.other_name}</strong>
                </Link>
                <div className="small muted">
                  {r.type}
                  {r.note && ` · ${r.note}`}
                </div>
              </div>
              <div className="actions">
                <Button
                  size="sm"
                  variant="ghost"
                  iconOnly
                  icon={<Trash />}
                  title="Remove"
                  onClick={async () => {
                    if (await confirm({ title: `Remove relation to ${r.other_name}?`, confirm: "Remove", danger: true })) delRel.mutate(r.id);
                  }}
                />
              </div>
            </div>
          ))
        )}
      </Card>
      <Card title="Organizations" actions={<Button size="sm" icon={<Plus />} onClick={() => setAddOrg(true)}>Add</Button>} bodyless>
        {person.memberships.length === 0 ? (
          <Empty title="No organizations">Employers, schools, clubs and groups this person belongs to.</Empty>
        ) : (
          person.memberships.map((m) => (
            <div key={m.id} className="list-item">
              <div className="grow">
                <Link to={`/organizations/${m.org_id}`}>
                  <strong>{m.org_name}</strong>
                </Link>
                <div className="small muted">
                  {m.role || "member"}
                  {(m.start_date || m.end_date) && ` · ${formatDate(m.start_date) || "?"} – ${m.end_date ? formatDate(m.end_date) : "present"}`}
                  {m.note && ` · ${m.note}`}
                </div>
              </div>
              <div className="actions">
                <Button
                  size="sm"
                  variant="ghost"
                  iconOnly
                  icon={<Trash />}
                  title="Remove"
                  onClick={async () => {
                    if (await confirm({ title: `Remove ${person.name} from ${m.org_name}?`, confirm: "Remove", danger: true })) delMem.mutate(m.id);
                  }}
                />
              </div>
            </div>
          ))
        )}
      </Card>
      <div style={{ gridColumn: "1 / -1" }}>
        <PossibleLinks person={person} />
      </div>
      {addRel && <AddRelationDialog person={person} onClose={() => setAddRel(false)} />}
      {addOrg && <MembershipDialog personId={person.id} onClose={() => setAddOrg(false)} />}
    </div>
  );
}

export function AddRelationDialog({ person, onClose, initialOther = "", initialNote = "" }: { person: PersonDetail; onClose: () => void; initialOther?: string; initialNote?: string }) {
  const info = useInfo();
  const people = useQuery({ queryKey: ["people", "", "", ""], queryFn: () => api.get<PersonSummary[]>("/people?q=&kind=&tag=") });
  const [other, setOther] = useState(initialOther);
  const [type, setType] = useState("");
  const [note, setNote] = useState(initialNote);
  const refresh = useRefreshPerson(person.id);
  const toast = useToast();
  const qc = useQueryClient();
  const add = useMutation({
    mutationFn: () => api.post(`/people/${enc(person.id)}/relations`, { other_id: other, type, note }),
    onSuccess: () => {
      refresh();
      qc.invalidateQueries({ queryKey: ["person", other] });
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const candidates = (people.data ?? []).filter((p) => p.id !== person.id);
  const valid = other && type.trim();
  return (
    <Dialog
      title="Add relation"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!valid} loading={add.isPending} onClick={() => add.mutate()}>
            Add
          </Button>
        </>
      }
    >
      <div className="stack">
        <Field label="Person">
          <select className="select" value={other} onChange={(e) => setOther(e.target.value)} autoFocus>
            <option value="">Choose…</option>
            {candidates.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
                {p.kind === "sockpuppet" ? " (sock puppet)" : ""}
              </option>
            ))}
          </select>
        </Field>
        <Field label={`${person.name} is the … of this person`} hint="Pick a type or write your own.">
          <input className="input" list="relation-types" value={type} onChange={(e) => setType(e.target.value)} placeholder="friend" />
          <datalist id="relation-types">
            {info.data?.relation_types.map((t) => (
              <option key={t} value={t} />
            ))}
          </datalist>
        </Field>
        <Field label="Note">
          <input className="input" value={note} onChange={(e) => setNote(e.target.value)} />
        </Field>
      </div>
    </Dialog>
  );
}

/** Adds a membership; given personId it picks an organization, given orgId it picks a person. */
export function MembershipDialog({ personId, orgId, onClose, onDone }: { personId?: string; orgId?: string; onClose: () => void; onDone?: () => void }) {
  const orgs = useQuery({ queryKey: ["organizations"], queryFn: () => api.get<Organization[]>("/organizations"), enabled: !orgId });
  const people = useQuery({ queryKey: ["people", "", "", ""], queryFn: () => api.get<PersonSummary[]>("/people?q=&kind=&tag="), enabled: !personId });
  const [pick, setPick] = useState("");
  const [newOrg, setNewOrg] = useState("");
  const [role, setRole] = useState("");
  const [start, setStart] = useState("");
  const [end, setEnd] = useState("");
  const refresh = useRefreshPerson(personId ?? "");
  const toast = useToast();
  const add = useMutation({
    mutationFn: async () => {
      let org = orgId ?? pick;
      if (!orgId && pick === "__new") {
        const o = await api.post<Organization>("/organizations", { name: newOrg.trim() });
        org = o.id;
      }
      return api.post("/memberships", { org_id: org, person_id: personId ?? pick, role, start_date: start, end_date: end });
    },
    onSuccess: () => {
      if (personId) refresh();
      onDone?.();
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const valid = pick && (pick !== "__new" || newOrg.trim());
  return (
    <Dialog
      title={orgId ? "Add member" : "Add organization"}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!valid} loading={add.isPending} onClick={() => add.mutate()}>
            Add
          </Button>
        </>
      }
    >
      <div className="stack">
        {orgId ? (
          <Field label="Person">
            <select className="select" value={pick} onChange={(e) => setPick(e.target.value)} autoFocus>
              <option value="">Choose…</option>
              {people.data?.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </Field>
        ) : (
          <>
            <Field label="Organization">
              <select className="select" value={pick} onChange={(e) => setPick(e.target.value)} autoFocus>
                <option value="">Choose…</option>
                {orgs.data?.map((o) => (
                  <option key={o.id} value={o.id}>
                    {o.name}
                  </option>
                ))}
                <option value="__new">+ New organization…</option>
              </select>
            </Field>
            {pick === "__new" && (
              <Field label="Name of the new organization">
                <input className="input" value={newOrg} onChange={(e) => setNewOrg(e.target.value)} autoFocus />
              </Field>
            )}
          </>
        )}
        <Field label="Role">
          <input className="input" value={role} onChange={(e) => setRole(e.target.value)} placeholder="Employee, student, member…" />
        </Field>
        <div className="form-grid">
          <Field label="From">
            <input className="input" value={start} onChange={(e) => setStart(e.target.value)} placeholder="YYYY-MM-DD" />
          </Field>
          <Field label="Until">
            <input className="input" value={end} onChange={(e) => setEnd(e.target.value)} placeholder="empty = current" />
          </Field>
        </div>
      </div>
    </Dialog>
  );
}
