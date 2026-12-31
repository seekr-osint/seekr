import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Search, Users } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { Person, PersonSummary } from "../lib/types";
import { relativeTime } from "../lib/format";
import { Alert, Avatar, Badge, Button, Dialog, Empty, Field, Loading, Segmented, TagInput, useToast } from "../components/ui";

export function useTags() {
  return useQuery({ queryKey: ["tags"], queryFn: () => api.get<string[]>("/tags") });
}

export default function People() {
  const nav = useNavigate();
  const [q, setQ] = useState("");
  const [kind, setKind] = useState<"" | "target" | "sockpuppet">("");
  const [tag, setTag] = useState("");
  const [creating, setCreating] = useState(false);
  const tags = useTags();
  const people = useQuery({
    queryKey: ["people", q, kind, tag],
    queryFn: () => api.get<PersonSummary[]>(`/people?q=${enc(q)}&kind=${kind}&tag=${enc(tag)}`),
    placeholderData: (prev) => prev,
  });

  const filtered = q || kind || tag;

  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1>People</h1>
          <p className="subtitle">Targets and sock puppet identities in your database.</p>
        </div>
        <div className="page-actions">
          <Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)}>
            New person
          </Button>
        </div>
      </div>

      <div className="row wrap" style={{ marginBottom: 12 }}>
        <div className="search-input" style={{ flex: "1 1 280px", maxWidth: 420 }}>
          <Search />
          <input className="input" placeholder="Search names, emails, usernames, notes…" value={q} onChange={(e) => setQ(e.target.value)} autoFocus />
        </div>
        <Segmented
          value={kind}
          onChange={setKind}
          options={[
            { id: "", label: "All" },
            { id: "target", label: "Targets" },
            { id: "sockpuppet", label: "Sock puppets" },
          ]}
        />
        {tags.data && tags.data.length > 0 && (
          <select className="select" style={{ width: 180 }} value={tag} onChange={(e) => setTag(e.target.value)}>
            <option value="">All tags</option>
            {tags.data.map((t) => (
              <option key={t}>{t}</option>
            ))}
          </select>
        )}
      </div>

      <div className="card">
        {people.isLoading ? (
          <Loading />
        ) : people.isError ? (
          <div className="card-body">
            <Alert tone="danger">{errorMessage(people.error)}</Alert>
          </div>
        ) : people.data!.length === 0 ? (
          filtered ? (
            <Empty icon={<Search />} title="No matches">
              Try a different search or clear the filters.
            </Empty>
          ) : (
            <Empty icon={<Users />} title="No people yet">
              <p>Create a person to start collecting identifiers, accounts and notes.</p>
              <Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)} style={{ marginTop: 12 }}>
                New person
              </Button>
            </Empty>
          )
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Tags</th>
                  <th style={{ textAlign: "right" }}>Identifiers</th>
                  <th style={{ textAlign: "right" }}>Accounts</th>
                  <th>Updated</th>
                </tr>
              </thead>
              <tbody>
                {people.data!.map((p) => (
                  <tr key={p.id} className="clickable" onClick={() => nav(`/people/${p.id}`)}>
                    <td>
                      <div className="row" style={{ minWidth: 0 }}>
                        <Avatar name={p.name} mediaId={p.avatar_id || undefined} />
                        <div style={{ minWidth: 0 }}>
                          <div className="row" style={{ gap: 6 }}>
                            <strong className="truncate">{p.name}</strong>
                            {p.kind === "sockpuppet" && <Badge tone="warning">sock puppet</Badge>}
                          </div>
                          {(p.aliases.length > 0 || p.summary) && (
                            <div className="small muted truncate" style={{ maxWidth: 420 }}>
                              {p.aliases.length > 0 ? `aka ${p.aliases.join(", ")}` : p.summary}
                            </div>
                          )}
                          {p.note_match && (
                            <div className="small muted truncate" style={{ maxWidth: 420 }} title={p.note_match}>
                              Notes: <Marked text={p.note_match} query={q} />
                            </div>
                          )}
                        </div>
                      </div>
                    </td>
                    <td>
                      <div className="row wrap" style={{ gap: 4 }}>
                        {p.tags.map((t) => (
                          <Badge key={t}>{t}</Badge>
                        ))}
                      </div>
                    </td>
                    <td style={{ textAlign: "right" }}>{p.item_count}</td>
                    <td style={{ textAlign: "right" }}>{p.account_count}</td>
                    <td className="muted nowrap">{relativeTime(p.updated_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {creating && <NewPersonDialog onClose={() => setCreating(false)} onCreated={(p) => nav(`/people/${p.id}`)} />}
    </div>
  );
}

/** Text with the first occurrence of the query marked. */
function Marked({ text, query }: { text: string; query: string }) {
  const at = text.toLowerCase().indexOf(query.trim().toLowerCase());
  if (at < 0) return <>{text}</>;
  const end = at + query.trim().length;
  return (
    <>
      {text.slice(0, at)}
      <mark>{text.slice(at, end)}</mark>
      {text.slice(end)}
    </>
  );
}

export function NewPersonDialog({
  onClose,
  onCreated,
  initial,
}: {
  onClose: () => void;
  onCreated: (p: Person) => void;
  initial?: Partial<Person>;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const tags = useTags();
  const [name, setName] = useState(initial?.name ?? "");
  const [kind, setKind] = useState<Person["kind"]>(initial?.kind ?? "target");
  const [summary, setSummary] = useState(initial?.summary ?? "");
  const [personTags, setPersonTags] = useState<string[]>(initial?.tags ?? []);
  const create = useMutation({
    mutationFn: () => api.post<Person>("/people", { ...initial, name, kind, summary, tags: personTags }),
    onSuccess: (p) => {
      qc.invalidateQueries({ queryKey: ["people"] });
      qc.invalidateQueries({ queryKey: ["tags"] });
      toast(`Created ${p.name}`);
      onCreated(p);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (name.trim()) create.mutate();
  };
  return (
    <Dialog
      title="New person"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" loading={create.isPending} disabled={!name.trim()} onClick={() => create.mutate()}>
            Create
          </Button>
        </>
      }
    >
      <form className="stack" onSubmit={submit}>
        <Field label="Name">
          <input className="input" value={name} onChange={(e) => setName(e.target.value)} autoFocus placeholder="Full name or best guess" />
        </Field>
        <Field label="Type">
          <Segmented
            value={kind}
            onChange={setKind}
            options={[
              { id: "target", label: "Target" },
              { id: "sockpuppet", label: "Sock puppet" },
            ]}
          />
        </Field>
        <Field label="Summary" hint="One line shown in lists, e.g. why this person is of interest.">
          <input className="input" value={summary} onChange={(e) => setSummary(e.target.value)} />
        </Field>
        <Field label="Tags">
          <TagInput value={personTags} onChange={setPersonTags} suggestions={tags.data} />
        </Field>
        <button type="submit" hidden />
      </form>
    </Dialog>
  );
}
