import { useState, type FormEvent, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { UserPlus } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { Person, PersonSummary } from "../lib/types";
import { Alert, Button, Dialog, Field, Loading, useToast } from "./ui";

/** Shared frame for a tool: title, a one-line form and the result area. */
export function ToolPage({
  title,
  description,
  children,
}: {
  title: string;
  description: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1>{title}</h1>
          <p className="subtitle">{description}</p>
        </div>
      </div>
      <div className="stack">{children}</div>
    </div>
  );
}

export function ToolForm({
  value,
  onChange,
  onSubmit,
  placeholder,
  button = "Look up",
  loading,
  children,
  inputMode,
}: {
  value: string;
  onChange: (v: string) => void;
  onSubmit: (v: string) => void;
  placeholder: string;
  button?: string;
  loading?: boolean;
  children?: ReactNode;
  inputMode?: "text" | "email" | "tel" | "url";
}) {
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (value.trim()) onSubmit(value.trim());
  };
  return (
    <form className="row wrap" onSubmit={submit}>
      <input
        className="input"
        style={{ flex: "1 1 260px", maxWidth: 440 }}
        value={value}
        placeholder={placeholder}
        onChange={(e) => onChange(e.target.value)}
        type={inputMode === "email" ? "email" : inputMode === "tel" ? "tel" : "text"}
        autoFocus
        spellCheck={false}
        autoCapitalize="off"
      />
      {children}
      <Button type="submit" variant="primary" loading={loading} disabled={!value.trim()}>
        {button}
      </Button>
    </form>
  );
}

/** Runs a GET lookup once per submitted input and caches it for the session. */
export function useLookup<T>(key: string, input: string, path: (v: string) => string) {
  return useQuery({
    queryKey: ["tool", key, input],
    queryFn: () => api.get<T>(path(input)),
    enabled: !!input,
    retry: false,
    staleTime: Infinity,
  });
}

export function ToolResult<T>({ q, children, idle }: { q: ReturnType<typeof useLookup<T>>; children: (d: T) => ReactNode; idle?: ReactNode }) {
  if (q.fetchStatus === "idle" && q.status === "pending") return idle ? <>{idle}</> : null;
  if (q.isLoading) return <Loading label="Looking up" />;
  if (q.isError) return <Alert tone="danger">{errorMessage(q.error)}</Alert>;
  return <>{children(q.data as T)}</>;
}

/**
 * Saves a found identifier (or accounts) to a person, existing or new.
 * `save` receives the chosen person's id.
 */
export function SaveToPerson({
  label = "Save to person",
  suggestedName = "",
  save,
}: {
  label?: string;
  suggestedName?: string;
  save: (personId: string) => Promise<unknown>;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button icon={<UserPlus />} onClick={() => setOpen(true)}>
        {label}
      </Button>
      {open && <SaveDialog suggestedName={suggestedName} save={save} onClose={() => setOpen(false)} />}
    </>
  );
}

function SaveDialog({ suggestedName, save, onClose }: { suggestedName: string; save: (personId: string) => Promise<unknown>; onClose: () => void }) {
  const people = useQuery({ queryKey: ["people", "", "", ""], queryFn: () => api.get<PersonSummary[]>("/people?q=&kind=&tag=") });
  const [pick, setPick] = useState("");
  const [name, setName] = useState(suggestedName);
  const qc = useQueryClient();
  const toast = useToast();
  const run = useMutation({
    mutationFn: async () => {
      let id = pick;
      if (pick === "__new") {
        const p = await api.post<Person>("/people", { name: name.trim(), kind: "target" });
        id = p.id;
      }
      await save(id);
      return id;
    },
    onSuccess: (id) => {
      qc.invalidateQueries({ queryKey: ["people"] });
      qc.invalidateQueries({ queryKey: ["person", id] });
      qc.invalidateQueries({ queryKey: ["graph"] });
      toast("Saved");
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const valid = pick && (pick !== "__new" || name.trim());
  return (
    <Dialog
      title="Save to person"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!valid} loading={run.isPending} onClick={() => run.mutate()}>
            Save
          </Button>
        </>
      }
    >
      <div className="stack">
        <Field label="Person">
          <select className="select" value={pick} onChange={(e) => setPick(e.target.value)} autoFocus>
            <option value="">Choose…</option>
            <option value="__new">+ New person…</option>
            {people.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        {pick === "__new" && (
          <Field label="Name">
            <input className="input" value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
        )}
      </div>
    </Dialog>
  );
}

export const saveItem = (kind: string, value: string, source: string, data?: Record<string, unknown>) => (personId: string) =>
  api.post(`/people/${enc(personId)}/items`, { kind, value, source, confidence: 100, data: data ?? {} });
