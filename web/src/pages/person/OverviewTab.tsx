import { useEffect, useState } from "react";
import { Pencil } from "lucide-react";
import type { Person, PersonDetail } from "../../lib/types";
import { CIVIL_STATUS, GENDERS, KIND_META } from "../../lib/kinds";
import { ageFrom, formatDate } from "../../lib/format";
import { Button, Card, Empty, ExtLink, Field, Segmented, TagInput, useToast } from "../../components/ui";
import { useTags } from "../People";
import { useSavePerson } from "./PersonPage";

function pick(p: PersonDetail): Person {
  const { items: _i, accounts: _a, relations: _r, memberships: _m, media: _media, ...core } = p;
  return core;
}

export function OverviewTab({ person, onTab }: { person: PersonDetail; onTab: (t: "identifiers" | "accounts" | "relations") => void }) {
  const [editing, setEditing] = useState(false);
  const confirmedAccounts = person.accounts.filter((a) => a.status === "confirmed");
  const pendingAccounts = person.accounts.filter((a) => a.status === "found").length;
  const keyKinds = ["email", "phone", "username", "address", "occupation"];

  return (
    <div className="grid-2">
      <Card
        title="Profile"
        actions={!editing && <Button size="sm" variant="ghost" icon={<Pencil />} onClick={() => setEditing(true)}>Edit</Button>}
      >
        {editing ? <ProfileForm person={person} onDone={() => setEditing(false)} /> : <ProfileView p={person} />}
      </Card>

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

function ProfileView({ p }: { p: Person }) {
  const age = ageFrom(p.birthday);
  const rows: [string, string][] = [
    ["Name", p.name],
    ["Aliases", p.aliases.join(", ")],
    ["Birthday", p.birthday ? `${formatDate(p.birthday)}${age !== null ? ` (age ${age})` : ""}` : ""],
    ["Gender", p.gender],
    ["Nationality", p.nationality],
    ["Ethnicity", p.ethnicity],
    ["Civil status", p.civil_status],
    ["Religion", p.religion],
    ["Browser profile", p.browser_profile],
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
        save.mutate(p, {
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
          <input className="input" value={p.birthday} placeholder="YYYY-MM-DD" onChange={(e) => set("birthday", e.target.value)} />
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
