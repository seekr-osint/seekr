import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Briefcase, Calendar, Camera, Download, FileText, Flag, MapPin, Plus, Sparkles, Trash, UserRound } from "lucide-react";
import { Link } from "react-router-dom";
import { useState } from "react";
import { api, enc, errorMessage } from "../../lib/api";
import type { Case, Evidence, Person, PersonDetail } from "../../lib/types";
import { formatBirthday, relativeTime } from "../../lib/format";
import { Alert, Avatar, Badge, Button, Card, Loading, Tabs, useConfirm, useToast } from "../../components/ui";
import { CaptureDialog, EvidenceList } from "../../components/evidence";
import { ResearchDialog } from "../../components/research";
import { VisitRequests, useVisits } from "../../components/visits";
import { useCases } from "../Cases";
import { OverviewTab } from "./OverviewTab";
import { IdentifiersTab } from "./IdentifiersTab";
import { AccountsTab } from "./AccountsTab";
import { RelationsTab } from "./RelationsTab";
import { MediaTab } from "./MediaTab";
import { NotesTab } from "./NotesTab";
import { FilesPanel } from "../../components/files";
import { HistoryTab } from "./HistoryTab";

type TabId = "overview" | "identifiers" | "accounts" | "relations" | "media" | "files" | "evidence" | "notes" | "history";

export function usePerson(id: string) {
  return useQuery({ queryKey: ["person", id], queryFn: () => api.get<PersonDetail>(`/people/${enc(id)}`) });
}

/**
 * Saves the core person fields; used by the overview and notes tabs. Leave
 * notes out unless they were edited: the server then keeps the current ones,
 * which an AI run may have added to since the page was loaded.
 */
export function useSavePerson(id: string) {
  const qc = useQueryClient();
  const toast = useToast();
  return useMutation({
    mutationFn: (p: Omit<Person, "notes"> & { notes?: string }) => api.put<Person>(`/people/${enc(id)}`, p),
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
  const [research, setResearch] = useState(false);
  const visits = useVisits(id);
  const openVisits = (visits.data ?? []).filter((v) => v.status === "pending").length;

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
                <Calendar /> {formatBirthday(p.birthday)}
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
          <PersonCases personId={id} />
        </div>
        <div className="page-actions">
          <Button icon={<Sparkles />} onClick={() => setResearch(true)} title="Let an AI client search the web for more on this person">
            Research with AI
          </Button>
          <a className="btn" href={`/api/people/${enc(id)}/report.html`} target="_blank" rel="noreferrer" title="Open an HTML report to read or print">
            <FileText /> Report
          </a>
          <a className="btn ghost icon" href={`/api/people/${enc(id)}/markdown?download=1`} title="Download as Markdown">
            <Download />
          </a>
          <Button variant="ghost" iconOnly icon={<Trash />} title="Delete person" onClick={onDelete} />
        </div>
      </div>

      {research && <ResearchDialog personId={id} onClose={() => setResearch(false)} />}
      <Tabs<TabId>
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "overview", label: "Overview" },
          { id: "identifiers", label: "Identifiers", count: p.items.length },
          { id: "accounts", label: "Accounts", count: p.accounts.filter((a) => a.status !== "rejected").length },
          { id: "relations", label: "Relations", count: p.relations.length + p.memberships.length },
          { id: "media", label: "Media", count: p.media.length },
          { id: "files", label: "Files" },
          { id: "evidence", label: "Evidence", count: openVisits || undefined },
          { id: "notes", label: "Notes", icon: p.notes ? <FileText size={14} /> : undefined },
          { id: "history", label: "History" },
        ]}
      />
      <div style={{ marginTop: 20 }}>
        {tab === "overview" && <OverviewTab person={p} onTab={setTab} />}
        {tab === "identifiers" && <IdentifiersTab person={p} />}
        {tab === "accounts" && <AccountsTab person={p} />}
        {tab === "relations" && <RelationsTab person={p} />}
        {tab === "media" && <MediaTab person={p} />}
        {tab === "files" && <FilesPanel owner="person" id={p.id} canEdit />}
        {tab === "evidence" && <PersonEvidence personId={id} />}
        {tab === "notes" && <NotesTab person={p} />}
        {tab === "history" && <HistoryTab personId={p.id} />}
      </div>
    </div>
  );
}

function PersonCases({ personId }: { personId: string }) {
  const q = useQuery({ queryKey: ["person-cases", personId], queryFn: () => api.get<Case[]>(`/people/${enc(personId)}/cases`) });
  const all = useCases();
  const [adding, setAdding] = useState(false);
  const qc = useQueryClient();
  const toast = useToast();
  const add = useMutation({
    mutationFn: (caseId: string) => api.put(`/cases/${enc(caseId)}/people/${enc(personId)}`, {}),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["person-cases", personId] });
      qc.invalidateQueries({ queryKey: ["person", personId] });
      qc.invalidateQueries({ queryKey: ["cases"] });
      setAdding(false);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const cases = q.data ?? [];
  const available = (all.data ?? []).filter((c) => c.status === "open" && !cases.some((x) => x.id === c.id));
  return (
    <div className="row wrap" style={{ gap: 6, marginTop: 8 }}>
      {cases.map((c) => (
        <Link key={c.id} to={`/cases/${c.id}`} className="badge accent" title={c.purpose}>
          <Briefcase /> {c.name}
        </Link>
      ))}
      {adding ? (
        <select className="select" style={{ width: 200, height: 26 }} autoFocus defaultValue="" onBlur={() => setAdding(false)} onChange={(e) => e.target.value && add.mutate(e.target.value)}>
          <option value="">Add to case…</option>
          {available.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
      ) : (
        available.length > 0 && (
          <button className="badge" onClick={() => setAdding(true)} title="Add to a case">
            <Plus /> case
          </button>
        )
      )}
    </div>
  );
}

function PersonEvidence({ personId }: { personId: string }) {
  const q = useQuery({ queryKey: ["evidence", "person", personId], queryFn: () => api.get<Evidence[]>(`/people/${enc(personId)}/evidence`) });
  const [capturing, setCapturing] = useState(false);
  return (
    <div className="stack">
      <VisitRequests personId={personId} />
      <Card
        title="Captured pages"
        actions={
          <Button size="sm" icon={<Camera />} onClick={() => setCapturing(true)}>
            Capture page
          </Button>
        }
        bodyless
      >
        {q.isLoading ? <Loading /> : <EvidenceList items={q.data ?? []} />}
        {capturing && <CaptureDialog personId={personId} onClose={() => setCapturing(false)} />}
      </Card>
    </div>
  );
}
