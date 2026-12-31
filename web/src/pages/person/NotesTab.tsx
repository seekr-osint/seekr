import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Trash } from "lucide-react";
import type { AILogEntry, PersonDetail } from "../../lib/types";
import { api, enc, errorMessage } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/format";
import { Alert, Badge, Button, Card, CopyButton, Loading, useConfirm, useToast } from "../../components/ui";
import { useSavePerson } from "./PersonPage";

/** Adds lines appended to the stored notes since `base` to an edited draft. */
function withAppended(base: string, draft: string, latest: string): string {
  if (latest === base || !latest.startsWith(base)) return draft;
  return [draft.trimEnd(), latest.slice(base.length).trimStart()].filter(Boolean).join("\n");
}

export function NotesTab({ person }: { person: PersonDetail }) {
  return (
    <div className="stack">
      <Notes person={person} />
      <AILog personId={person.id} />
    </div>
  );
}

function Notes({ person }: { person: PersonDetail }) {
  const [notes, setNotes] = useState(person.notes);
  // The stored notes the draft is based on.
  const base = useRef(person.notes);
  const save = useSavePerson(person.id);
  const toast = useToast();
  // An AI run may add notes while you type: keep the draft and add them.
  useEffect(() => {
    const old = base.current;
    base.current = person.notes;
    setNotes((draft) => (draft === old ? person.notes : withAppended(old, draft, person.notes)));
  }, [person.notes]);
  const dirty = notes !== person.notes;

  // Warn before leaving with unsaved notes.
  useEffect(() => {
    if (!dirty) return;
    const h = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", h);
    return () => window.removeEventListener("beforeunload", h);
  }, [dirty]);

  const [checking, setChecking] = useState(false);
  const submit = async () => {
    setChecking(true);
    try {
      const latest = await api.get<PersonDetail>(`/people/${enc(person.id)}`);
      const { items: _i, accounts: _a, relations: _r, memberships: _m, media: _media, profile_suggestions: _s, ...core } = latest;
      const merged = withAppended(base.current, notes, latest.notes);
      base.current = latest.notes;
      setNotes(merged);
      save.mutate(
        { ...core, notes: merged },
        {
          onSuccess: () => {
            base.current = merged;
            toast("Notes saved");
          },
        },
      );
    } catch (e) {
      toast(errorMessage(e), true);
    } finally {
      setChecking(false);
    }
  };
  const saving = checking || save.isPending;

  return (
    <Card title="Notes">
      <div className="stack-sm">
        <textarea
          className="textarea"
          aria-label="Notes"
          style={{ minHeight: 280, fontFamily: "var(--font-mono)", fontSize: "var(--fs-sm)" }}
          value={notes}
          placeholder="Free-form notes. Markdown is kept as-is and included in the report. AI clients can read them and add short facts, marked with their name."
          onChange={(e) => setNotes(e.target.value)}
          onKeyDown={(e) => {
            if ((e.ctrlKey || e.metaKey) && e.key === "s") {
              e.preventDefault();
              if (dirty && !saving) submit();
            }
          }}
        />
        <div className="row">
          <Button variant="primary" disabled={!dirty} loading={saving} onClick={submit}>
            Save notes
          </Button>
          {dirty && <span className="muted small">Unsaved changes · Ctrl+S to save</span>}
        </div>
      </div>
    </Card>
  );
}

/** What AI clients wrote about their work: searches, findings, dead ends. */
function AILog({ personId }: { personId: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const q = useQuery({ queryKey: ["ai-log", personId], queryFn: () => api.get<AILogEntry[]>(`/people/${enc(personId)}/ai-log`) });
  const del = useMutation({
    mutationFn: (id: string) => api.del(`/people/${enc(personId)}/ai-log/${enc(id)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["ai-log", personId] }),
    onError: (e) => toast(errorMessage(e), true),
  });
  const onDelete = async (id: string) => {
    if (await confirm({ title: "Delete this log entry?", confirm: "Delete", danger: true })) del.mutate(id);
  };
  const entries = q.data ?? [];
  return (
    <Card title="AI log" bodyless>
      {q.isLoading && <Loading />}
      {q.error && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
      {q.data && entries.length === 0 && (
        <p className="card-body muted small">Nothing yet. AI clients write here what they searched, found and ruled out. The log is not part of the report.</p>
      )}
      <div className="ai-log">
        {entries.map((e, i) => (
          <details key={e.id} open={i === 0}>
            <summary className="small">
              <span className="muted">{e.created_at.includes("T") ? formatDateTime(e.created_at) : formatDate(e.created_at + "T00:00:00")}</span> <Badge>{e.source}</Badge>{" "}
              <span className="faint ai-log-preview">{e.text.slice(0, 100)}</span>
            </summary>
            <div className="ai-log-body">
              <div className="pre small break">{e.text}</div>
              <div className="row" style={{ marginTop: 8 }}>
                <CopyButton text={e.text} label="Copy" />
                <Button size="sm" variant="ghost" icon={<Trash />} onClick={() => onDelete(e.id)}>
                  Delete
                </Button>
              </div>
            </div>
          </details>
        ))}
      </div>
    </Card>
  );
}
