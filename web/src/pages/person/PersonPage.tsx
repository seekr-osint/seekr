import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Calendar, Download, FileText, Flag, MapPin, Trash, UserRound } from "lucide-react";
import { api, enc, errorMessage } from "../../lib/api";
import type { Person, PersonDetail } from "../../lib/types";
import { ageFrom, formatDate, relativeTime } from "../../lib/format";
import { Alert, Avatar, Badge, Button, Loading, Tabs, useConfirm, useToast } from "../../components/ui";
import { OverviewTab } from "./OverviewTab";
import { IdentifiersTab } from "./IdentifiersTab";
import { AccountsTab } from "./AccountsTab";
import { RelationsTab } from "./RelationsTab";
import { MediaTab } from "./MediaTab";
import { NotesTab } from "./NotesTab";

type TabId = "overview" | "identifiers" | "accounts" | "relations" | "media" | "notes";

export function usePerson(id: string) {
  return useQuery({ queryKey: ["person", id], queryFn: () => api.get<PersonDetail>(`/people/${enc(id)}`) });
}

/** Saves the core person fields; used by the overview and notes tabs. */
export function useSavePerson(id: string) {
  const qc = useQueryClient();
  const toast = useToast();
  return useMutation({
    mutationFn: (p: Person) => api.put<Person>(`/people/${enc(id)}`, p),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["person", id] });
      qc.invalidateQueries({ queryKey: ["people"] });
      qc.invalidateQueries({ queryKey: ["tags"] });
    },
    onError: (e) => toast(errorMessage(e), true),
  });
}

/** Invalidates everything that depends on one person's data. */
export function useRefreshPerson(id: string) {
  const qc = useQueryClient();
  return () => {
    qc.invalidateQueries({ queryKey: ["person", id] });
    qc.invalidateQueries({ queryKey: ["people"] });
    qc.invalidateQueries({ queryKey: ["graph"] });
    qc.invalidateQueries({ queryKey: ["map"] });
  };
}

export default function PersonPage() {
  const { id = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const tab = (params.get("tab") as TabId) || "overview";
  const setTab = (t: TabId) => setParams(t === "overview" ? {} : { tab: t }, { replace: true });
  const person = usePerson(id);
  const nav = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();

  const del = useMutation({
    mutationFn: () => api.del(`/people/${enc(id)}`),
    onSuccess: () => {
      nav("/people");
      qc.invalidateQueries({ queryKey: ["people"] });
      qc.invalidateQueries({ queryKey: ["graph"] });
      setTimeout(() => qc.removeQueries({ queryKey: ["person", id] }));
      toast("Person deleted");
    },
    onError: (e) => toast(errorMessage(e), true),
  });

  if (person.isLoading) return <Loading />;
  if (person.isError)
    return (
      <div className="page">
        <Alert tone="danger">{errorMessage(person.error)}</Alert>
      </div>
    );
  const p = person.data!;
  const age = ageFrom(p.birthday);
  const location = p.items.find((i) => i.kind === "address" && !i.end_date)?.value;

  const onDelete = async () => {
    const ok = await confirm({
      title: `Delete ${p.name}?`,
      body: <p className="muted">All identifiers, accounts, relations, media and notes of this person are deleted. This cannot be undone.</p>,
      confirm: "Delete",
      danger: true,
    });
    if (ok) del.mutate();
  };

  return (
    <div className="page">
      <div className="profile-header">
        <Avatar name={p.name} mediaId={p.avatar_id || undefined} size="lg" />
        <div className="info">
          <h1>
            {p.name}
            {p.kind === "sockpuppet" && <Badge tone="warning">sock puppet</Badge>}
          </h1>
          {p.aliases.length > 0 && <div className="muted">aka {p.aliases.join(", ")}</div>}
          <div className="profile-facts">
            {p.birthday && (
              <span>
                <Calendar /> {formatDate(p.birthday)}
                {age !== null && ` (${age})`}
              </span>
            )}
            {p.gender && (
              <span>
                <UserRound /> {p.gender}
              </span>
            )}
            {p.nationality && (
              <span>
                <Flag /> {p.nationality}
              </span>
            )}
            {location && (
              <span>
                <MapPin /> {location}
              </span>
            )}
            <span className="faint">updated {relativeTime(p.updated_at)}</span>
          </div>
          {p.tags.length > 0 && (
            <div className="row wrap" style={{ gap: 4, marginTop: 8 }}>
              {p.tags.map((t) => (
                <Badge key={t}>{t}</Badge>
              ))}
            </div>
          )}
          {p.summary && <p style={{ marginTop: 8 }}>{p.summary}</p>}
        </div>
        <div className="page-actions">
          <a className="btn" href={`/api/people/${enc(id)}/markdown?download=1`} title="Download a Markdown report">
            <Download /> Report
          </a>
          <Button variant="ghost" iconOnly icon={<Trash />} title="Delete person" onClick={onDelete} />
        </div>
      </div>

      <Tabs<TabId>
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "overview", label: "Overview" },
          { id: "identifiers", label: "Identifiers", count: p.items.length },
          { id: "accounts", label: "Accounts", count: p.accounts.filter((a) => a.status !== "rejected").length },
          { id: "relations", label: "Relations", count: p.relations.length + p.memberships.length },
          { id: "media", label: "Media", count: p.media.length },
          { id: "notes", label: "Notes", icon: p.notes ? <FileText size={14} /> : undefined },
        ]}
      />
      <div style={{ marginTop: 20 }}>
        {tab === "overview" && <OverviewTab person={p} onTab={setTab} />}
        {tab === "identifiers" && <IdentifiersTab person={p} />}
        {tab === "accounts" && <AccountsTab person={p} />}
        {tab === "relations" && <RelationsTab person={p} />}
        {tab === "media" && <MediaTab person={p} />}
        {tab === "notes" && <NotesTab person={p} />}
      </div>
    </div>
  );
}
