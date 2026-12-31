import { useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { GitMerge, Link2, Upload, Wand2 } from "lucide-react";
import { api, enc, errorMessage } from "../../lib/api";
import type { Account, Item, LinkSuggestion, PersonDetail, Transform } from "../../lib/types";
import { Alert, Badge, Button, Card, Dialog, Empty, Field, Loading, Segmented, useConfirm, useToast } from "../../components/ui";
import { useRefreshPerson } from "./PersonPage";
import { AddRelationDialog } from "./RelationsTab";

interface ExpandResult {
  created_items: Item[];
  created_accounts: Account[];
  lookups: number;
  log: string[];
}

/** Runs transforms from a person's identifiers and accounts. */
export function ExpandDialog({ person, onClose }: { person: PersonDetail; onClose: () => void }) {
  const q = useQuery({
    queryKey: ["transforms"],
    queryFn: () => api.get<{ transforms: Transform[]; field_mapping: Record<string, string>; max_depth: number; max_lookups: number }>("/transforms"),
  });
  const [picked, setPicked] = useState<string[] | null>(null);
  const [depth, setDepth] = useState(1);
  const refresh = useRefreshPerson(person.id);
  const toast = useToast();
  const run = useMutation({
    mutationFn: () => api.post<ExpandResult>(`/people/${enc(person.id)}/expand`, { transforms: picked ?? [], depth }),
    onSuccess: () => refresh(),
    onError: (e) => toast(errorMessage(e), true),
  });
  const all = q.data?.transforms ?? [];
  const selected = picked ?? all.filter((t) => t.id !== "username_scan").map((t) => t.id);
  const kinds = new Set([...person.items.map((i) => i.kind), ...(person.accounts.length ? ["account"] : [])]);
  const toggle = (id: string) => setPicked(selected.includes(id) ? selected.filter((x) => x !== id) : [...selected, id]);
  const r = run.data;
  return (
    <Dialog
      title="Expand with transforms"
      onClose={onClose}
      wide
      footer={
        r ? (
          <Button variant="primary" onClick={onClose}>
            Done
          </Button>
        ) : (
          <>
            <Button onClick={onClose}>Cancel</Button>
            <Button variant="primary" icon={<Wand2 />} loading={run.isPending} disabled={selected.length === 0} onClick={() => run.mutate()}>
              Run
            </Button>
          </>
        )
      }
    >
      {q.isLoading ? (
        <Loading />
      ) : r ? (
        <div className="stack">
          <Alert>
            Found {r.created_items.length} new identifier{r.created_items.length === 1 ? "" : "s"} and {r.created_accounts.length} account
            {r.created_accounts.length === 1 ? "" : "s"} with {r.lookups} network lookup{r.lookups === 1 ? "" : "s"}. Everything was stored as a suggestion or found account for
            you to review.
          </Alert>
          {r.created_items.length > 0 && (
            <div className="stack-sm">
              <h3>Suggested identifiers</h3>
              {r.created_items.map((i) => (
                <div key={i.id} className="row" style={{ gap: 6 }}>
                  <Badge>{i.kind}</Badge> <strong className="break">{i.value}</strong> <span className="small muted">from {i.source}</span>
                </div>
              ))}
            </div>
          )}
          {r.created_accounts.length > 0 && (
            <div className="stack-sm">
              <h3>Found accounts</h3>
              {r.created_accounts.map((a) => (
                <div key={a.id || a.service + a.username} className="row" style={{ gap: 6 }}>
                  <Badge>{a.service}</Badge> {a.username}
                </div>
              ))}
            </div>
          )}
          {r.log.length > 0 && (
            <details>
              <summary className="small muted">Log ({r.log.length})</summary>
              <pre className="pre small">{r.log.join("\n")}</pre>
            </details>
          )}
        </div>
      ) : (
        <div className="stack">
          <p className="muted small">
            Transforms pivot from the identifiers and accounts this person already has to new ones. Results are stored as <strong>suggestions</strong> that you confirm or reject;
            nothing becomes a fact automatically. At most {q.data?.max_lookups} network lookups per run.
          </p>
          <div className="list card">
            {all.map((t) => {
              const applies = t.input.some((k) => kinds.has(k));
              return (
                <label key={t.id} className="list-item" style={{ opacity: applies ? 1 : 0.55, cursor: "pointer" }}>
                  <input type="checkbox" checked={selected.includes(t.id)} onChange={() => toggle(t.id)} />
                  <div className="grow">
                    <div className="row" style={{ gap: 6 }}>
                      <strong>{t.name}</strong>
                      {t.network ? <Badge>network</Badge> : <Badge tone="success">offline</Badge>}
                      {!applies && <span className="small faint">no {t.input.join("/")} yet</span>}
                    </div>
                    <div className="small muted">{t.description}</div>
                  </div>
                </label>
              );
            })}
          </div>
          <Field label="Depth" hint="Depth 2 also pivots from what depth 1 found. Higher depth finds more, including more false leads.">
            <Segmented<string>
              value={String(depth)}
              onChange={(v) => setDepth(Number(v))}
              options={Array.from({ length: q.data?.max_depth ?? 2 }, (_, i) => ({ id: String(i + 1), label: String(i + 1) }))}
            />
          </Field>
        </div>
      )}
    </Dialog>
  );
}

/** Imports results of other OSINT tools into a person. */
export function ImportDialog({ personId, onClose }: { personId: string; onClose: () => void }) {
  const [format, setFormat] = useState("auto");
  const fileRef = useRef<HTMLInputElement>(null);
  const [text, setText] = useState("");
  const refresh = useRefreshPerson(personId);
  const toast = useToast();
  const run = useMutation({
    mutationFn: (body: string) => api.post<{ format: string; accounts: number; items: number }>(`/people/${enc(personId)}/import?format=${format}`, body),
    onSuccess: (r) => {
      refresh();
      toast(`Imported ${r.accounts} accounts and ${r.items} identifiers from ${r.format}`);
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Dialog
      title="Import tool results"
      onClose={onClose}
      wide
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button icon={<Upload />} onClick={() => fileRef.current?.click()}>
            Choose file…
          </Button>
          <Button variant="primary" disabled={!text.trim()} loading={run.isPending} onClick={() => run.mutate(text)}>
            Import pasted text
          </Button>
        </>
      }
    >
      <div className="stack">
        <p className="muted small">
          Supported: <strong>Sherlock</strong> (<code>--csv</code> or the .txt list), <strong>Maigret</strong> (<code>-J simple</code> or <code>-J ndjson</code>) and{" "}
          <strong>SpiderFoot</strong> (CSV export). Accounts are added as <em>found</em>, identifiers as <em>suggested</em>.
        </p>
        <Field label="Format">
          <select className="select" style={{ width: 200 }} value={format} onChange={(e) => setFormat(e.target.value)}>
            <option value="auto">Detect automatically</option>
            <option value="sherlock">Sherlock</option>
            <option value="maigret">Maigret</option>
            <option value="spiderfoot">SpiderFoot</option>
          </select>
        </Field>
        <textarea className="textarea" rows={8} placeholder="…or paste the output here" value={text} onChange={(e) => setText(e.target.value)} spellCheck={false} />
        <input
          ref={fileRef}
          type="file"
          hidden
          accept=".csv,.txt,.json,.ndjson"
          onChange={async (e) => {
            const f = e.target.files?.[0];
            if (f) run.mutate(await f.text());
            e.target.value = "";
          }}
        />
      </div>
    </Dialog>
  );
}

/** People sharing identifiers with this one: relate or merge. */
export function PossibleLinks({ person }: { person: PersonDetail }) {
  const q = useQuery({ queryKey: ["person", person.id, "suggestions"], queryFn: () => api.get<LinkSuggestion[]>(`/people/${enc(person.id)}/suggestions`) });
  const [relate, setRelate] = useState<LinkSuggestion | null>(null);
  const [merge, setMerge] = useState<LinkSuggestion | null>(null);
  if (q.isLoading) return null;
  const list = q.data ?? [];
  return (
    <Card title="Possible links" bodyless>
      {list.length === 0 ? (
        <Empty title="No overlaps">People who share emails, phone numbers, usernames, accounts or other identifiers with {person.name} appear here.</Empty>
      ) : (
        <div className="list">
          {list.map((s) => (
            <div key={s.person_id} className="list-item" style={{ alignItems: "flex-start" }}>
              <div className="grow">
                <div className="row" style={{ gap: 6 }}>
                  <Link to={`/people/${s.person_id}`}>
                    <strong>{s.person_name}</strong>
                  </Link>
                  {s.person_kind === "sockpuppet" && <Badge tone="warning">sock puppet</Badge>}
                  <Badge tone={s.score >= 8 ? "danger" : s.score >= 4 ? "warning" : undefined} title="Overlap score">
                    score {s.score}
                  </Badge>
                </div>
                <div className="small muted">{s.reasons.join(" · ")}</div>
              </div>
              <div className="actions row">
                <Button size="sm" icon={<Link2 />} onClick={() => setRelate(s)}>
                  Relate
                </Button>
                <Button size="sm" icon={<GitMerge />} onClick={() => setMerge(s)} title="Same person: merge into this profile">
                  Merge
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}
      {relate && <AddRelationDialog person={person} initialOther={relate.person_id} initialNote={relate.reasons.join("; ")} onClose={() => setRelate(null)} />}
      {merge && <MergeDialog person={person} other={merge} onClose={() => setMerge(null)} />}
    </Card>
  );
}

function MergeDialog({ person, other, onClose }: { person: PersonDetail; other: LinkSuggestion; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const nav = useNavigate();
  const confirm = useConfirm();
  const [keep, setKeep] = useState<"this" | "other">("this");
  const run = useMutation({
    mutationFn: () =>
      keep === "this"
        ? api.post(`/people/${enc(person.id)}/merge`, { other_id: other.person_id })
        : api.post(`/people/${enc(other.person_id)}/merge`, { other_id: person.id }),
    onSuccess: () => {
      const kept = keep === "this" ? person.id : other.person_id;
      qc.invalidateQueries({ queryKey: ["people"] });
      qc.invalidateQueries({ queryKey: ["person"] });
      qc.invalidateQueries({ queryKey: ["graph"] });
      toast("People merged");
      onClose();
      nav(`/people/${kept}`);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const keptName = keep === "this" ? person.name : other.person_name;
  const goneName = keep === "this" ? other.person_name : person.name;
  return (
    <Dialog
      title="Merge people"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="danger"
            icon={<GitMerge />}
            loading={run.isPending}
            onClick={async () => {
              if (await confirm({ title: `Merge ${goneName} into ${keptName}?`, body: <p className="muted">{goneName} is deleted after everything has been moved. This cannot be undone.</p>, confirm: "Merge", danger: true }))
                run.mutate();
            }}
          >
            Merge
          </Button>
        </>
      }
    >
      <div className="stack">
        <Field label="Keep">
          <Segmented<"this" | "other">
            value={keep}
            onChange={setKeep}
            options={[
              { id: "this", label: person.name },
              { id: "other", label: other.person_name },
            ]}
          />
        </Field>
        <p className="muted">
          All identifiers, accounts, relations, organizations, images, cases, captures and monitors of <strong>{goneName}</strong> move to <strong>{keptName}</strong>. Duplicates
          are dropped, the name becomes an alias, notes are appended and empty profile fields are filled in.
        </p>
      </div>
    </Dialog>
  );
}
