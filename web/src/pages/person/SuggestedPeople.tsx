import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Check, Sparkles, X } from "lucide-react";
import { api, enc, errorMessage } from "../../lib/api";
import type { Person, PersonDetail, PersonSuggestion } from "../../lib/types";
import { KIND_META } from "../../lib/kinds";
import { Alert, Badge, Button, Card, Dialog, ExtLink, Field, useToast } from "../../components/ui";
import { useInfo } from "../../App";
import { useRefreshPerson } from "./PersonPage";

/** People an AI client suggests to add because they are connected to this one. */
export function SuggestedPeople({ person }: { person: PersonDetail }) {
  const list = person.person_suggestions ?? [];
  const [accepting, setAccepting] = useState<PersonSuggestion | null>(null);
  const refresh = useRefreshPerson(person.id);
  const toast = useToast();
  const reject = useMutation({
    mutationFn: (id: string) => api.post(`/people/${enc(person.id)}/person-suggestions/${enc(id)}/reject`),
    onSuccess: () => toast("Rejected"),
    onError: (e) => toast(errorMessage(e), true),
    onSettled: refresh,
  });
  if (list.length === 0) return null;
  const caseName = (id: string) => person.cases?.find((c) => c.id === id)?.name;
  return (
    <Card title={`Suggested people (${list.length})`} bodyless>
      {list.map((g) => (
        <div key={g.id} className="list-item suggested-row" style={{ alignItems: "flex-start" }}>
          <span className="faint" style={{ display: "inline-flex", marginTop: 2 }}>
            <Sparkles size={15} />
          </span>
          <div className="grow">
            <div className="row wrap" style={{ gap: 6 }}>
              <strong className="break">{g.name}</strong>
              {g.relation && <Badge>{g.relation}</Badge>}
              {caseName(g.case_id) && <Badge tone="accent">case: {caseName(g.case_id)}</Badge>}
              <Badge tone={g.confidence < 50 ? "warning" : undefined} title="Confidence">
                {g.confidence}%
              </Badge>
            </div>
            {g.summary && <div className="small break">{g.summary}</div>}
            <div className="small break item-reason">{g.reason}</div>
            {g.identifiers.length > 0 && (
              <div className="small muted break">{g.identifiers.map((i) => `${KIND_META[i.kind]?.label ?? i.kind}: ${i.value}`).join(" · ")}</div>
            )}
            {g.matches.length > 0 && (
              <div className="small">
                Maybe already recorded:{" "}
                {g.matches.map((m, i) => (
                  <span key={m.id}>
                    {i > 0 && ", "}
                    <Link to={`/people/${m.id}`}>{m.name}</Link>
                  </span>
                ))}
              </div>
            )}
            <div className="small muted break">
              source: {g.source}
              {g.source_url && (
                <>
                  {" · "}
                  <ExtLink href={g.source_url} />
                </>
              )}
            </div>
          </div>
          <div className="row" style={{ gap: 4, flex: "none" }}>
            <Button size="sm" icon={<Check />} onClick={() => setAccepting(g)}>
              Add…
            </Button>
            <Button size="sm" variant="ghost" iconOnly icon={<X />} title="Reject" disabled={reject.isPending} onClick={() => reject.mutate(g.id)} />
          </div>
        </div>
      ))}
      {accepting && <AcceptDialog person={person} g={accepting} onClose={() => setAccepting(null)} />}
    </Card>
  );
}

function AcceptDialog({ person, g, onClose }: { person: PersonDetail; g: PersonSuggestion; onClose: () => void }) {
  const info = useInfo();
  const qc = useQueryClient();
  const toast = useToast();
  const refresh = useRefreshPerson(person.id);
  const allCases = person.cases ?? [];
  const [existing, setExisting] = useState("");
  const [name, setName] = useState(g.name);
  const [relation, setRelation] = useState(g.relation);
  // Without a suggested case all are chosen: someone in no case is visible to every user.
  const [cases, setCases] = useState<string[]>(allCases.some((c) => c.id === g.case_id) ? [g.case_id] : allCases.map((c) => c.id));
  const add = useMutation({
    mutationFn: () => api.post<Person>(`/people/${enc(person.id)}/person-suggestions/${enc(g.id)}/accept`, { name, relation, case_ids: cases, existing_id: existing }),
    onSuccess: (p) => {
      qc.invalidateQueries({ queryKey: ["person", p.id] });
      qc.invalidateQueries({ queryKey: ["cases"] });
      qc.invalidateQueries({ queryKey: ["case"] });
      toast(existing ? `Linked ${p.name}` : `${p.name} was added`);
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
    onSettled: refresh,
  });
  const valid = (existing || name.trim()) && (relation.trim() || cases.length > 0);
  return (
    <Dialog
      title={`Add ${g.name}`}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!valid} loading={add.isPending} onClick={() => add.mutate()}>
            {existing ? "Link person" : "Create person"}
          </Button>
        </>
      }
    >
      <div className="stack">
        {g.matches.length > 0 && (
          <>
            <Alert tone="warning">Someone with a similar name or the same identifier is already recorded.</Alert>
            <Field label="Person">
              <select className="select" aria-label="Person" value={existing} onChange={(e) => setExisting(e.target.value)}>
                <option value="">Create a new person</option>
                {g.matches.map((m) => (
                  <option key={m.id} value={m.id}>
                    Use the recorded {m.name}
                  </option>
                ))}
              </select>
            </Field>
          </>
        )}
        {!existing && (
          <Field label="Name">
            <input className="input" aria-label="Name" value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
        )}
        <Field label={`This person is the … of ${person.name}`} hint="Leave empty when they only share a case.">
          <input className="input" aria-label="Relation" list="suggested-relation-types" value={relation} onChange={(e) => setRelation(e.target.value)} />
          <datalist id="suggested-relation-types">
            {info.data?.relation_types.map((t) => (
              <option key={t} value={t} />
            ))}
          </datalist>
        </Field>
        {allCases.length > 0 && (
          <Field label="Add to cases">
            <div className="stack-sm">
              {allCases.map((c) => (
                <label key={c.id} className="row">
                  <input type="checkbox" checked={cases.includes(c.id)} onChange={(e) => setCases(e.target.checked ? [...cases, c.id] : cases.filter((x) => x !== c.id))} />
                  {c.name}
                </label>
              ))}
            </div>
          </Field>
        )}
        {g.identifiers.length > 0 && <p className="small muted">The identifiers are added as suggestions for you to confirm on their page.</p>}
      </div>
    </Dialog>
  );
}
