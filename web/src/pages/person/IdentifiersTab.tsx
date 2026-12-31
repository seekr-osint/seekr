import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Check, ChevronDown, ChevronRight, FileInput, Pencil, Plus, ScanSearch, Terminal, Trash, Wand2, X } from "lucide-react";
import { Link } from "react-router-dom";
import { api, enc, errorMessage } from "../../lib/api";
import type { Item, PersonDetail } from "../../lib/types";
import { KIND_META, LOOKUP_KINDS } from "../../lib/kinds";
import { formatDate, relativeTime } from "../../lib/format";
import { Badge, Button, CopyButton, Dialog, Empty, Field, useConfirm, useToast } from "../../components/ui";
import { EpicLookupLink } from "../../components/epic";
import { LookupView } from "../../components/results";
import { WalletLookupView, type WalletLookup } from "../../components/wallet";
import { useRefreshPerson } from "./PersonPage";
import { CAREER_KINDS, careerFields, careerValue, type CareerFields } from "../../components/career";
import { ExpandDialog, ImportDialog } from "./automation";

const KIND_ORDER = Object.keys(KIND_META);

export function IdentifiersTab({ person }: { person: PersonDetail }) {
  const [editing, setEditing] = useState<Partial<Item> | null>(null);
  const [expanding, setExpanding] = useState(false);
  const [importing, setImporting] = useState(false);
  const suggested = person.items.filter((i) => i.status === "suggested");
  const refresh = useRefreshPerson(person.id);
  const toast = useToast();
  const review = useMutation({
    mutationFn: ({ ids, action }: { ids: string[]; action: "confirm" | "reject" }) => api.post(`/people/${enc(person.id)}/items/review`, { ids, action }),
    onSuccess: refresh,
    onError: (e) => toast(errorMessage(e), true),
  });
  const groups = KIND_ORDER.map((k) => ({ kind: k, items: person.items.filter((i) => i.kind === k) })).filter((g) => g.items.length);
  const unknown = person.items.filter((i) => !KIND_META[i.kind]);

  return (
    <div className="stack">
      <div className="row wrap">
        <Button variant="primary" icon={<Plus />} onClick={() => setEditing({ kind: "email" })}>
          Add identifier
        </Button>
        <Button icon={<Wand2 />} onClick={() => setExpanding(true)} title="Pivot from these identifiers with transforms">
          Expand
        </Button>
        <Button icon={<FileInput />} onClick={() => setImporting(true)} title="Import Sherlock, Maigret or SpiderFoot results">
          Import results
        </Button>
        <span className="muted small">Emails, phone numbers, IPs, domains and crypto wallets can be looked up directly from here.</span>
      </div>
      {suggested.length > 0 && (
        <div className="notice-bar" style={{ marginBottom: 0 }}>
          <span className="grow">
            <strong>{suggested.length}</strong> suggested identifier{suggested.length === 1 ? "" : "s"} from transforms, imports or AI clients need review. They are marked below.
          </span>
          <Button size="sm" icon={<Check />} loading={review.isPending} onClick={() => review.mutate({ ids: suggested.map((i) => i.id), action: "confirm" })}>
            Confirm all
          </Button>
          <Button size="sm" variant="ghost" icon={<X />} onClick={() => review.mutate({ ids: suggested.map((i) => i.id), action: "reject" })}>
            Reject all
          </Button>
        </div>
      )}
      <div className="card">
        {groups.length === 0 && unknown.length === 0 ? (
          <Empty title="No identifiers yet">Every piece of information about this person is an identifier with a source, a confidence and optional dates.</Empty>
        ) : (
          <>
            {groups.map((g) => (
              <div key={g.kind} className="kind-group">
                <div className="kind-group-title">
                  {KIND_META[g.kind].icon}
                  {KIND_META[g.kind].plural}
                  <span className="spacer" />
                  <button className="btn ghost sm" style={{ height: 22 }} onClick={() => setEditing({ kind: g.kind })} title={`Add ${KIND_META[g.kind].label.toLowerCase()}`}>
                    <Plus />
                  </button>
                </div>
                {g.items.map((it) => (
                  <ItemRow key={it.id} item={it} personId={person.id} onEdit={() => setEditing(it)} />
                ))}
              </div>
            ))}
            {unknown.map((it) => (
              <ItemRow key={it.id} item={it} personId={person.id} onEdit={() => setEditing(it)} />
            ))}
          </>
        )}
      </div>
      {editing && <ItemDialog personId={person.id} item={editing} onClose={() => setEditing(null)} />}
      {expanding && <ExpandDialog person={person} onClose={() => setExpanding(false)} />}
      {importing && <ImportDialog personId={person.id} onClose={() => setImporting(false)} />}
    </div>
  );
}

function ItemRow({ item, personId, onEdit }: { item: Item; personId: string; onEdit: () => void }) {
  const [open, setOpen] = useState(false);
  const refresh = useRefreshPerson(personId);
  const toast = useToast();
  const confirm = useConfirm();
  const lookup = useMutation({
    mutationFn: () => api.post<Item>(`/items/${enc(item.id)}/lookup`),
    onSuccess: () => {
      refresh();
      setOpen(true);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const del = useMutation({
    mutationFn: () => api.del(`/items/${enc(item.id)}`),
    onSuccess: refresh,
    onError: (e) => toast(errorMessage(e), true),
  });
  const review = useMutation({
    mutationFn: (action: "confirm" | "reject") => api.post(`/people/${enc(personId)}/items/review`, { ids: [item.id], action }),
    onSuccess: refresh,
    onError: (e) => toast(errorMessage(e), true),
  });
  const isSuggested = item.status === "suggested";
  const hasLookup = !!item.data?.lookup;
  const canLookup = LOOKUP_KINDS.has(item.kind);
  const dates = item.start_date || item.end_date ? `${formatDate(item.start_date) || "?"} – ${item.end_date ? formatDate(item.end_date) : "present"}` : "";

  return (
    <>
      <div className={isSuggested ? "list-item suggested-row" : "list-item"}>
        {hasLookup ? (
          <button className="btn ghost sm icon" onClick={() => setOpen(!open)} title={open ? "Hide lookup" : "Show lookup"}>
            {open ? <ChevronDown /> : <ChevronRight />}
          </button>
        ) : (
          <span style={{ width: 28 }} />
        )}
        <div className="grow">
          <div className="row wrap" style={{ gap: 6 }}>
            <strong className="break">{item.value}</strong>
            {isSuggested && <Badge tone="warning">suggested</Badge>}
            {item.label && item.label.length <= 40 && <Badge>{item.label}</Badge>}
            {item.confidence > 0 && item.confidence < 100 && (
              <Badge tone={item.confidence < 50 ? "warning" : undefined} title="Confidence">
                {item.confidence}%
              </Badge>
            )}
          </div>
          {item.label && item.label.length > 40 && <div className="small break item-reason">{item.label}</div>}
          {(dates || item.source) && (
            <div className="small muted break">
              {dates}
              {dates && item.source && " · "}
              {item.source && <>source: {item.source}</>}
            </div>
          )}
        </div>
        <div className="actions">
          {isSuggested && (
            <>
              <Button size="sm" icon={<Check />} onClick={() => review.mutate("confirm")} title="Confirm: it belongs to this person">
                Confirm
              </Button>
              <Button size="sm" variant="ghost" iconOnly icon={<X />} onClick={() => review.mutate("reject")} title="Reject and delete" />
            </>
          )}
          <CopyButton text={item.value} />
          {canLookup && (
            <Button
              size="sm"
              variant="ghost"
              icon={<ScanSearch />}
              loading={lookup.isPending}
              onClick={() => lookup.mutate()}
              title={item.data?.looked_up_at ? `Looked up ${relativeTime(item.data.looked_up_at)}` : "Run lookup"}
            >
              {hasLookup ? "Refresh" : "Look up"}
            </Button>
          )}
          {item.kind === "username" && <EpicLookupLink username={item.value} compact />}
          {EXTERNAL_KINDS[item.kind] && (
            <Link
              className="btn ghost sm icon"
              title="Run an external tool on this"
              to={`/tools/external?tool=${EXTERNAL_KINDS[item.kind]}&input=${enc(item.value)}&person=${enc(item.person_id)}`}
            >
              <Terminal />
            </Link>
          )}
          <Button size="sm" variant="ghost" iconOnly icon={<Pencil />} title="Edit" onClick={onEdit} />
          <Button
            size="sm"
            variant="ghost"
            iconOnly
            icon={<Trash />}
            title="Delete"
            onClick={async () => {
              if (await confirm({ title: `Delete ${item.value}?`, confirm: "Delete", danger: true })) del.mutate();
            }}
          />
        </div>
      </div>
      {open && hasLookup && (
        <div style={{ padding: "12px 16px 16px 56px", borderBottom: "1px solid var(--border)", background: "var(--surface-2)" }}>
          <div className="faint small" style={{ marginBottom: 8 }}>
            Looked up {relativeTime(item.data.looked_up_at)}
          </div>
          {item.kind === "crypto" ? (
            <WalletLookupView r={item.data.lookup as WalletLookup} personId={item.person_id} />
          ) : (
            <LookupView kind={item.kind} data={item.data.lookup} />
          )}
        </div>
      )}
    </>
  );
}

export function ItemDialog({ personId, item, onClose, onSaved }: { personId: string; item: Partial<Item>; onClose: () => void; onSaved?: () => void }) {
  const isNew = !item.id;
  const [it, setIt] = useState<Partial<Item>>({ confidence: 100, ...item });
  const refresh = useRefreshPerson(personId);
  const toast = useToast();
  const meta = KIND_META[it.kind ?? "other"] ?? KIND_META.other;
  const set = <K extends keyof Item>(k: K, v: Item[K]) => setIt((x) => ({ ...x, [k]: v }));
  const confirm = useConfirm();
  const del = useMutation({
    mutationFn: () => api.del(`/items/${enc(item.id!)}`),
    onSuccess: () => {
      refresh();
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const isCareer = CAREER_KINDS.has(it.kind ?? "");
  const cf = careerFields({ data: it.data ?? {} });
  // Older career entries hold free text only; keep the value field for them.
  const structured = isCareer && (isNew || !!cf.title || !!cf.organization);
  const setField = (k: keyof CareerFields, v: string) => setIt((x) => ({ ...x, data: { ...(x.data ?? {}), [k]: v } }));
  const body = (): Partial<Item> => (structured ? { ...it, value: careerValue(it.kind!, cf) } : it);
  const save = useMutation({
    mutationFn: () => (isNew ? api.post<Item>(`/people/${enc(personId)}/items`, body()) : api.put<Item>(`/items/${enc(item.id!)}`, body())),
    onSuccess: () => {
      onSaved?.();
      refresh();
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const valid = structured ? !!(cf.title?.trim() || cf.organization?.trim()) : !!it.value?.trim();
  const edu = it.kind === "education";

  return (
    <Dialog
      title={isNew ? "Add identifier" : `Edit ${meta.label.toLowerCase()}`}
      onClose={onClose}
      footer={
        <>
          {!isNew && (
            <>
              <Button
                variant="danger"
                icon={<Trash />}
                loading={del.isPending}
                onClick={async () => {
                  if (await confirm({ title: `Delete this ${meta.label.toLowerCase()}?`, confirm: "Delete", danger: true })) del.mutate();
                }}
              >
                Delete
              </Button>
              <span className="spacer" />
            </>
          )}
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!valid} loading={save.isPending} onClick={() => save.mutate()}>
            {isNew ? "Add" : "Save"}
          </Button>
        </>
      }
    >
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault();
          if (valid) save.mutate();
        }}
      >
        <div className="form-grid">
          <Field label="Type">
            <select className="select" value={it.kind} onChange={(e) => set("kind", e.target.value)}>
              {KIND_ORDER.map((k) => (
                <option key={k} value={k}>
                  {KIND_META[k].label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Label" hint="e.g. work, personal, old">
            <input className="input" value={it.label ?? ""} onChange={(e) => set("label", e.target.value)} />
          </Field>
          {structured ? (
            <>
              <Field label={edu ? "Degree" : "Title"}>
                <input className="input" value={cf.title ?? ""} placeholder={edu ? "MSc Computer Science" : "Software Engineer"} onChange={(e) => setField("title", e.target.value)} autoFocus />
              </Field>
              <Field label={edu ? "School" : "Organization"}>
                <input className="input" value={cf.organization ?? ""} placeholder={edu ? "Karlsruhe Institute of Technology" : "Company"} onChange={(e) => setField("organization", e.target.value)} />
              </Field>
              {edu ? (
                <Field label="Field of study">
                  <input className="input" value={cf.field ?? ""} onChange={(e) => setField("field", e.target.value)} />
                </Field>
              ) : (
                <Field label="Employment type">
                  <input className="input" list="employment-types" value={cf.employment_type ?? ""} onChange={(e) => setField("employment_type", e.target.value)} />
                  <datalist id="employment-types">
                    {["full-time", "part-time", "self-employed", "freelance", "contract", "internship", "apprenticeship", "volunteer", "teaching", "research", "board"].map((t) => (
                      <option key={t} value={t} />
                    ))}
                  </datalist>
                </Field>
              )}
              <Field label="Location">
                <input className="input" value={cf.location ?? ""} placeholder="City, region or remote" onChange={(e) => setField("location", e.target.value)} />
              </Field>
              <Field label="Description" className="span-all">
                <textarea className="textarea" rows={2} value={cf.description ?? ""} onChange={(e) => setField("description", e.target.value)} />
              </Field>
            </>
          ) : isCareer ? (
            <Field label="Value" className="span-all" hint="This older entry has no separate title and organization. Add one entry per position instead, then delete it.">
              <textarea className="textarea" rows={5} value={it.value ?? ""} onChange={(e) => set("value", e.target.value)} autoFocus />
            </Field>
          ) : (
            <Field label="Value" className="span-all">
              <input className="input" value={it.value ?? ""} placeholder={meta.placeholder} onChange={(e) => set("value", e.target.value)} autoFocus />
            </Field>
          )}
          <Field label="Source" className="span-all" hint="Where this came from: a URL, a document, a tool.">
            <input className="input" value={it.source ?? ""} onChange={(e) => set("source", e.target.value)} />
          </Field>
          <Field label={`Confidence: ${it.confidence ?? 100}%`}>
            <input type="range" min={0} max={100} step={5} value={it.confidence ?? 100} onChange={(e) => set("confidence", Number(e.target.value))} />
          </Field>
          <span />
          <Field label="From">
            <input className="input" value={it.start_date ?? ""} placeholder={isCareer || it.kind === "address" || it.kind === "location" ? "YYYY-MM or YYYY" : "YYYY-MM-DD"} onChange={(e) => set("start_date", e.target.value)} />
          </Field>
          <Field label="Until">
            <input className="input" value={it.end_date ?? ""} placeholder="empty = current" onChange={(e) => set("end_date", e.target.value)} />
          </Field>
        </div>
        <button type="submit" hidden />
      </form>
    </Dialog>
  );
}

/** The default external tool for an identifier kind. */
const EXTERNAL_KINDS: Record<string, string> = { email: "holehe", username: "sherlock", phone: "phoneinfoga", domain: "theharvester" };
