import { useEffect, useState } from "react";
import type { PersonDetail } from "../../lib/types";
import { Button, useToast } from "../../components/ui";
import { useSavePerson } from "./PersonPage";

export function NotesTab({ person }: { person: PersonDetail }) {
  const [notes, setNotes] = useState(person.notes);
  const save = useSavePerson(person.id);
  const toast = useToast();
  useEffect(() => setNotes(person.notes), [person.notes]);
  const dirty = notes !== person.notes;
  const { items: _i, accounts: _a, relations: _r, memberships: _m, media: _media, ...core } = person;

  // Warn before leaving with unsaved notes.
  useEffect(() => {
    if (!dirty) return;
    const h = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", h);
    return () => window.removeEventListener("beforeunload", h);
  }, [dirty]);

  const submit = () => save.mutate({ ...core, notes }, { onSuccess: () => toast("Notes saved") });

  return (
    <div className="stack-sm">
      <textarea
        className="textarea"
        style={{ minHeight: 360, fontFamily: "var(--font-mono)", fontSize: "var(--fs-sm)" }}
        value={notes}
        placeholder="Free-form notes. Markdown is kept as-is and included in the report."
        onChange={(e) => setNotes(e.target.value)}
        onKeyDown={(e) => {
          if ((e.ctrlKey || e.metaKey) && e.key === "s") {
            e.preventDefault();
            if (dirty) submit();
          }
        }}
      />
      <div className="row">
        <Button variant="primary" disabled={!dirty} loading={save.isPending} onClick={submit}>
          Save notes
        </Button>
        {dirty && <span className="muted small">Unsaved changes · Ctrl+S to save</span>}
      </div>
    </div>
  );
}
