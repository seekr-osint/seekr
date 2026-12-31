import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, History, RotateCcw, Sparkles, Trash, X } from "lucide-react";
import type { AILogEntry, Item, NoteSuggestion, NoteVersion, PersonDetail } from "../../lib/types";
import { api, enc, errorMessage } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/format";
import { Alert, Badge, Button, Card, CopyButton, Dialog, Empty, ExtLink, Loading, useConfirm, useToast } from "../../components/ui";
import { ItemDialog } from "./IdentifiersTab";
import { useRefreshPerson, useSavePerson } from "./PersonPage";

/** Adds lines appended to the stored notes since `base` to an edited draft. */
function withAppended(base: string, draft: string, latest: string): string {
  if (latest === base || !latest.startsWith(base)) return draft;
  return [draft.trimEnd(), latest.slice(base.length).trimStart()].filter(Boolean).join("\n");
}

export function NotesTab({ person }: { person: PersonDetail }) {
  return (
    <div className="stack">
      {!!person.note_suggestions?.length && <SuggestedNotes personId={person.id} list={person.note_suggestions} />}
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
  const [history, setHistory] = useState(false);
  const submit = async () => {
    setChecking(true);
    try {
      const latest = await api.get<PersonDetail>(`/people/${enc(person.id)}`);
      const { items: _i, accounts: _a, relations: _r, memberships: _m, media: _media, profile_suggestions: _s, note_suggestions: _n, person_suggestions: _p, cases: _c, ...core } = latest;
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
    <Card
      title="Notes"
      actions={
        <Button size="sm" variant="ghost" icon={<History />} onClick={() => setHistory(true)}>
          History
        </Button>
      }
    >
      <div className="stack-sm">
        <textarea
          className="textarea"
          aria-label="Notes"
          style={{ minHeight: 280, fontFamily: "var(--font-mono)", fontSize: "var(--fs-sm)" }}
          value={notes}
          placeholder="Free-form notes. Markdown is kept as-is and included in the report. AI clients can read them; what they suggest is only added when you keep it."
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
      {history && (
        <NotesHistory
          personId={person.id}
          onClose={() => setHistory(false)}
          onRestore={(text) => {
            setNotes(text);
            setHistory(false);
            toast("Loaded into the editor. Save to restore it.");
          }}
        />
      )}
    </Card>
  );
}

/** The kinds a one-line fact most often turns into. */
const guessKind = (text: string) => (/\b(car|van|truck|motorbike|motorcycle|drives|auto|wagen)\b/i.test(text) ? "vehicle" : "other");

/** Short facts proposed by AI clients: keep, turn into an identifier or remove. */
function SuggestedNotes({ personId, list }: { personId: string; list: NoteSuggestion[] }) {
  const refresh = useRefreshPerson(personId);
  const toast = useToast();
  const [converting, setConverting] = useState<NoteSuggestion | null>(null);
  const decide = useMutation({
    mutationFn: ({ id, action }: { id: string; action: "accept" | "reject" | "converted" }) =>
      api.post(`/people/${enc(personId)}/note-suggestions/${enc(id)}/${action}`),
    onSuccess: (_d, v) => {
      toast({ accept: "Added to the notes", reject: "Removed", converted: "Added as an identifier" }[v.action]);
      refresh();
    },
    onError: (e) => {
      toast(errorMessage(e), true);
      refresh();
    },
  });
  const draft = (g: NoteSuggestion): Partial<Item> => ({ kind: guessKind(g.text), value: g.text, source: [g.source, g.source_url].filter(Boolean).join(" ") });
  return (
    <Card title={`Suggested notes (${list.length})`} bodyless>
      {list.map((g) => (
        <div key={g.id} className="list-item suggested-row" style={{ alignItems: "flex-start" }}>
          <span className="faint" style={{ display: "inline-flex", marginTop: 2 }}>
            <Sparkles size={15} />
          </span>
          <div className="grow" style={{ minWidth: 0 }}>
            <div className="break">{g.text}</div>
            <div className="small muted break">
              {g.source} · {formatDateTime(g.created_at)}
              {g.source_url && (
                <>
                  {" · "}
                  <ExtLink href={g.source_url}>{g.source_url}</ExtLink>
                </>
              )}
            </div>
          </div>
          <div className="row wrap" style={{ gap: 4, flex: "none" }}>
            <Button size="sm" icon={<Check />} disabled={decide.isPending} onClick={() => decide.mutate({ id: g.id, action: "accept" })}>
              Keep
            </Button>
            <Button size="sm" variant="ghost" disabled={decide.isPending} onClick={() => setConverting(g)}>
              Make identifier
            </Button>
            <Button size="sm" variant="ghost" iconOnly icon={<X />} title="Remove" disabled={decide.isPending} onClick={() => decide.mutate({ id: g.id, action: "reject" })} />
          </div>
        </div>
      ))}
      {converting && (
        <ItemDialog
          personId={personId}
          item={draft(converting)}
          onSaved={() => decide.mutate({ id: converting.id, action: "converted" })}
          onClose={() => setConverting(null)}
        />
      )}
    </Card>
  );
}

function NotesHistory({ personId, onClose, onRestore }: { personId: string; onClose: () => void; onRestore: (text: string) => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const key = ["notes-history", personId];
  const q = useQuery({ queryKey: key, queryFn: () => api.get<NoteVersion[]>(`/people/${enc(personId)}/notes/history`), staleTime: 0 });
  const clear = useMutation({
    mutationFn: () => api.del(`/people/${enc(personId)}/notes/history`),
    onSuccess: () => qc.invalidateQueries({ queryKey: key }),
    onError: (e) => toast(errorMessage(e), true),
  });
  const list = q.data ?? [];
  return (
    <Dialog
      title="Notes history"
      wide
      onClose={onClose}
      footer={
        <>
          {list.length > 1 && (
            <Button
              variant="danger"
              icon={<Trash />}
              loading={clear.isPending}
              onClick={async () => {
                if (await confirm({ title: "Delete all older versions?", body: "The current notes stay.", confirm: "Delete", danger: true })) clear.mutate();
              }}
            >
              Clear history
            </Button>
          )}
          <Button onClick={onClose}>Close</Button>
        </>
      }
    >
      {q.isLoading && <Loading />}
      {q.error && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
      {q.data && list.length === 0 && <Empty title="No versions yet">Every saved change is kept here, up to 100 per person.</Empty>}
      <div className="ai-log">
        {list.map((v, i) => (
          <details key={v.id} open={i === 0}>
            <summary className="small">
              <span className="muted">{formatDateTime(v.created_at)}</span> {v.author && <Badge>{v.author}</Badge>} {i === 0 && <Badge tone="success">current</Badge>}{" "}
              <span className="faint">{changeSummary(list[i + 1]?.notes ?? "", v.notes)}</span>
            </summary>
            <div className="ai-log-body">
              <div className="pre small break">{v.notes || <span className="faint">(empty)</span>}</div>
              <div className="row" style={{ marginTop: 8 }}>
                <CopyButton text={v.notes} label="Copy" />
                {i > 0 && (
                  <Button size="sm" variant="ghost" icon={<RotateCcw />} onClick={() => onRestore(v.notes)}>
                    Restore
                  </Button>
                )}
              </div>
            </div>
          </details>
        ))}
      </div>
    </Dialog>
  );
}

/** How many lines a change added and removed. */
function changeSummary(before: string, after: string): string {
  const lines = (s: string) => s.split("\n").filter((l) => l.trim());
  const [a, b] = [lines(before), lines(after)];
  const added = b.filter((l) => !a.includes(l)).length;
  const removed = a.filter((l) => !b.includes(l)).length;
  return [added && `+${added}`, removed && `−${removed}`].filter(Boolean).join(" ") + (added || removed ? (added + removed === 1 ? " line" : " lines") : "");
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
  // The newest report that says what is open (an empty list counts).
  const latest = entries.findIndex((e) => e.open_questions);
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
              {!!e.open_questions?.length && (
                <div className="small" style={{ marginTop: 8 }}>
                  <strong>Open questions</strong>
                  {i === latest && <span className="muted"> · handed to the next run</span>}
                  <ul style={{ margin: "4px 0 0", paddingLeft: 18 }}>
                    {e.open_questions.map((x) => (
                      <li key={x} className="break">{x}</li>
                    ))}
                  </ul>
                </div>
              )}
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
