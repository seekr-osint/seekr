import { useEffect, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Check, Pencil, Sparkles, X } from "lucide-react";
import type { Person, PersonDetail, ProfileSuggestion } from "../../lib/types";
import { api, enc, errorMessage } from "../../lib/api";
import { CIVIL_STATUS, GENDERS, KIND_META } from "../../lib/kinds";
import { formatBirthday } from "../../lib/format";
import { Badge, Button, Card, Empty, ExtLink, Field, Segmented, TagInput, useToast } from "../../components/ui";
import { useTags } from "../People";
import { useRefreshPerson, useSavePerson } from "./PersonPage";
import { ItemDialog } from "./IdentifiersTab";
import { CareerTimeline, PlacesTimeline, PLACE_KINDS, currentPlace, formatYM } from "../../components/career";
import type { Item } from "../../lib/types";

function pick(p: PersonDetail): Person {
  const { items: _i, accounts: _a, relations: _r, memberships: _m, media: _media, profile_suggestions: _s, note_suggestions: _n, person_suggestions: _p, cases: _c, ...core } = p;
  return core;
}

export function OverviewTab({ person, onTab }: { person: PersonDetail; onTab: (t: "identifiers" | "accounts" | "relations") => void }) {
  const [editing, setEditing] = useState(false);
  const confirmedAccounts = person.accounts.filter((a) => a.status === "confirmed");
  const pendingAccounts = person.accounts.filter((a) => a.status === "found").length;
  const keyKinds = ["email", "phone", "username"];
  const places = person.items.filter((i) => PLACE_KINDS.has(i.kind));
  const [editingItem, setEditingItem] = useState<Partial<Item> | null>(null);
  const career = (["occupation", "education"] as const).map((kind) => ({ kind, items: person.items.filter((i) => i.kind === kind) }));

  return (
    <div className="grid-2">
      <div className="stack">
        {!!person.profile_suggestions?.length && <ProfileSuggestions personId={person.id} list={person.profile_suggestions} />}
        {!!person.person_suggestions?.length && (
          <div className="notice-bar" style={{ marginBottom: 0 }}>
            <span className="grow">
              <strong>{person.person_suggestions.length}</strong> suggested {person.person_suggestions.length === 1 ? "person" : "people"} connected to {person.name} need review.
            </span>
            <Button size="sm" onClick={() => onTab("relations")}>
              Review
            </Button>
          </div>
        )}
        <Card
          title="Profile"
          actions={!editing && <Button size="sm" variant="ghost" icon={<Pencil />} onClick={() => setEditing(true)}>Edit</Button>}
        >
          {editing ? <ProfileForm person={person} onDone={() => setEditing(false)} /> : <ProfileView p={person} items={person.items} />}
        </Card>
        {career.filter((c) => c.items.length > 0).map(({ kind, items }) => (
          <Card
            key={kind}
            title={kind === "occupation" ? "Experience" : "Education"}
            actions={
              <Button size="sm" variant="ghost" onClick={() => setEditingItem({ kind })}>
                Add
              </Button>
            }
            bodyless
          >
            <CareerTimeline items={items} kind={kind} onSelect={setEditingItem} />
          </Card>
        ))}
        {places.length > 0 && (
          <Card
            title="Places"
            actions={
              <Button size="sm" variant="ghost" onClick={() => setEditingItem({ kind: "address" })}>
                Add
              </Button>
            }
            bodyless
          >
            <PlacesTimeline items={places} onSelect={setEditingItem} />
          </Card>
        )}
        {editingItem && <ItemDialog personId={person.id} item={editingItem} onClose={() => setEditingItem(null)} />}
      </div>

      <div className="stack">
        <Card title="Key identifiers" actions={<Button size="sm" variant="ghost" onClick={() => onTab("identifiers")}>All</Button>} bodyless>
          {keyKinds.every((k) => !person.items.some((i) => i.kind === k)) ? (
            <Empty title="No identifiers yet">Add emails, phone numbers, usernames and more on the Identifiers tab.</Empty>
          ) : (
            keyKinds.map((k) => {
              const items = person.items.filter((i) => i.kind === k);
              if (!items.length) return null;
              return (
                <div key={k} className="list-item">
                  <span className="faint" style={{ width: 18, display: "inline-flex" }}>{KIND_META[k].icon}</span>
                  <span className="muted" style={{ width: 110 }}>{KIND_META[k].plural}</span>
                  <span className="grow break">{items.map((i) => i.value).join(", ")}</span>
                </div>
              );
            })
          )}
        </Card>
        <Card title="Confirmed accounts" actions={<Button size="sm" variant="ghost" onClick={() => onTab("accounts")}>All</Button>} bodyless>
          {confirmedAccounts.length === 0 ? (
            <Empty title="No confirmed accounts">
              {pendingAccounts > 0 ? `${pendingAccounts} found account(s) waiting for review.` : "Scan a username on the Accounts tab."}
            </Empty>
          ) : (
            confirmedAccounts.slice(0, 8).map((a) => (
              <div key={a.id} className="list-item">
                <strong style={{ width: 120 }} className="truncate">{a.service}</strong>
                <span className="grow truncate">
                  <ExtLink href={a.url}>{a.username}</ExtLink>
                </span>
              </div>
            ))
          )}
        </Card>
        {(person.relations.length > 0 || person.memberships.length > 0) && (
          <Card title="Connections" actions={<Button size="sm" variant="ghost" onClick={() => onTab("relations")}>All</Button>} bodyless>
            {person.relations.slice(0, 5).map((r) => (
              <div key={r.id} className="list-item">
                <span className="muted" style={{ width: 120 }}>{r.type}</span>
                <span className="grow">{r.other_name}</span>
              </div>
            ))}
            {person.memberships.slice(0, 5).map((m) => (
              <div key={m.id} className="list-item">
                <span className="muted" style={{ width: 120 }}>{m.role || "member"}</span>
                <span className="grow">{m.org_name}</span>
              </div>
            ))}
          </Card>
        )}
      </div>
    </div>
  );
}

const FIELD_LABELS: Record<ProfileSuggestion["field"], string> = {
  aliases: "Alias",
  birthday: "Birthday",
  gender: "Gender",
  nationality: "Nationality",
  ethnicity: "Ethnicity",
  civil_status: "Civil status",
  religion: "Religion",
};

/** Profile values proposed by AI clients or colleagues, waiting for review. */
function ProfileSuggestions({ personId, list }: { personId: string; list: ProfileSuggestion[] }) {
  const refresh = useRefreshPerson(personId);
  const toast = useToast();
  const decide = useMutation({
    mutationFn: ({ id, accept }: { id: string; accept: boolean }) =>
      api.post(`/people/${enc(personId)}/profile-suggestions/${enc(id)}/${accept ? "accept" : "reject"}`),
    onSuccess: (_d, v) => {
      toast(v.accept ? "Added to the profile" : "Rejected");
      refresh();
    },
    onError: (e) => {
      toast(errorMessage(e), true);
      refresh();
    },
  });
  return (
    <Card title={`Suggested profile fields (${list.length})`} bodyless>
      {list.map((g) => (
        <div key={g.id} className="list-item suggested-row" style={{ alignItems: "flex-start" }}>
          <span className="faint" style={{ display: "inline-flex", marginTop: 2 }}>
            <Sparkles size={15} />
          </span>
          <div className="grow">
            <div className="row wrap" style={{ gap: 6 }}>
              <span className="muted">{FIELD_LABELS[g.field] ?? g.field}:</span>
              <strong className="break">{g.field === "birthday" ? formatBirthday(g.value) : g.value}</strong>
              {g.confidence > 0 && <Badge tone={g.confidence < 50 ? "warning" : undefined} title="Confidence">{g.confidence}%</Badge>}
            </div>
            {g.current && g.field !== "aliases" && (
              <div className="small muted">
                Replaces <span className="break">{g.field === "birthday" ? formatBirthday(g.current) : g.current}</span>
              </div>
            )}
            {g.reason && <div className="small break item-reason">{g.reason}</div>}
            <div className="small muted break">source: {g.source}</div>
          </div>
          <div className="row" style={{ gap: 4, flex: "none" }}>
            <Button size="sm" icon={<Check />} disabled={decide.isPending} onClick={() => decide.mutate({ id: g.id, accept: true })}>
              Accept
            </Button>
            <Button size="sm" variant="ghost" iconOnly icon={<X />} title="Reject" disabled={decide.isPending} onClick={() => decide.mutate({ id: g.id, accept: false })} />
          </div>
        </div>
      ))}
    </Card>
  );
}

function ProfileView({ p, items }: { p: Person; items: Item[] }) {
  const home = currentPlace(items);
  const rows: [string, string][] = [
    ["Name", p.name],
    ["Location", home ? `${home.value}${home.start_date ? ` (since ${formatYM(home.start_date)})` : ""}${home.status === "suggested" ? " · suggested" : ""}` : ""],
    ["Aliases", p.aliases.join(", ")],
    ["Birthday", formatBirthday(p.birthday)],
    ["Gender", p.gender],
    ["Nationality", p.nationality],
    ["Ethnicity", p.ethnicity],
    ["Civil status", p.civil_status],
    ["Religion", p.religion],
    // Only sock puppets have a browser profile (where the identity is used from).
    ...(p.kind === "sockpuppet" ? ([["Browser profile", p.browser_profile]] as [string, string][]) : []),
    ["Summary", p.summary],
  ];
  return (
    <dl className="kv">
      {rows.map(([k, v]) => (
        <div key={k} style={{ display: "contents" }}>
          <dt>{k}</dt>
          <dd>{v || <span className="faint">—</span>}</dd>
        </div>
      ))}
    </dl>
  );
}

function ProfileForm({ person, onDone }: { person: PersonDetail; onDone: () => void }) {
  const [p, setP] = useState<Person>(() => pick(person));
  const save = useSavePerson(person.id);
  const toast = useToast();
  const tags = useTags();
  useEffect(() => setP(pick(person)), [person]);
  const set = <K extends keyof Person>(k: K, v: Person[K]) => setP((x) => ({ ...x, [k]: v }));
  const text = (k: keyof Person, label: string, placeholder?: string) => (
    <Field label={label}>
      <input className="input" value={p[k] as string} placeholder={placeholder} onChange={(e) => set(k, e.target.value as never)} />
    </Field>
  );

  return (
    <form
      className="stack"
      onSubmit={(e) => {
        e.preventDefault();
        if (!p.name.trim()) return;
        const { notes: _n, ...fields } = p;
        save.mutate(fields, {
          onSuccess: () => {
            toast("Saved");
            onDone();
          },
        });
      }}
    >
      <div className="form-grid">
        {text("name", "Name")}
        <Field label="Type">
          <Segmented
            value={p.kind}
            onChange={(v) => set("kind", v)}
            options={[
              { id: "target", label: "Target" },
              { id: "sockpuppet", label: "Sock puppet" },
            ]}
          />
        </Field>
        <Field label="Aliases" className="span-all">
          <TagInput value={p.aliases} onChange={(v) => set("aliases", v)} placeholder="Other names, nicknames" />
        </Field>
        <Field label="Birthday" hint="Leave the day or month out if unknown: 1990 or 1990-05.">
          <input className="input" value={p.birthday} placeholder="YYYY-MM-DD, YYYY or 1988/1991" onChange={(e) => set("birthday", e.target.value)} />
        </Field>
        <Field label="Gender">
          <select className="select" value={p.gender} onChange={(e) => set("gender", e.target.value)}>
            {[...new Set([...GENDERS, p.gender])].map((g) => (
              <option key={g} value={g}>{g || "Unknown"}</option>
            ))}
          </select>
        </Field>
        {text("nationality", "Nationality")}
        {text("ethnicity", "Ethnicity")}
        <Field label="Civil status">
          <select className="select" value={p.civil_status} onChange={(e) => set("civil_status", e.target.value)}>
            {[...new Set([...CIVIL_STATUS, p.civil_status])].map((g) => (
              <option key={g} value={g}>{g || "Unknown"}</option>
            ))}
          </select>
        </Field>
        {text("religion", "Religion")}
        {p.kind === "sockpuppet" && (
          <Field label="Browser profile" className="span-all" hint="The browser profile, container or VM this sock puppet is used from, so its sessions never mix with others.">
            <input className="input" value={p.browser_profile ?? ""} placeholder="e.g. Firefox container “Jane”, VM osint-02" onChange={(e) => set("browser_profile", e.target.value)} />
          </Field>
        )}
        <Field label="Summary" className="span-all">
          <input className="input" value={p.summary} onChange={(e) => set("summary", e.target.value)} />
        </Field>
        <Field label="Tags" className="span-all">
          <TagInput value={p.tags} onChange={(v) => set("tags", v)} suggestions={tags.data} />
        </Field>
      </div>
      <div className="row">
        <Button type="submit" variant="primary" loading={save.isPending} disabled={!p.name.trim()}>
          Save
        </Button>
        <Button type="button" onClick={onDone}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
