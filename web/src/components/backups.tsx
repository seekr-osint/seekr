import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, errorMessage } from "../lib/api";
import { formatDateTime } from "../lib/format";
import { Alert, Button, Card, Empty, Field, useToast } from "./ui";

type BackupSettings = {
  enabled: boolean;
  interval_hours: number;
  keep: number;
  dir: string;
  dir_resolved: string;
  passphrase_set: boolean;
  last_run: string;
  last_error: string;
  next_run: string;
};
type BackupFile = { name: string; size: number; modified: string };
type BackupState = { settings: BackupSettings; files: BackupFile[] };

const INTERVALS = [
  { hours: 6, label: "Every 6 hours" },
  { hours: 24, label: "Every day" },
  { hours: 168, label: "Every week" },
];

function formatSize(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(0)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** Encrypted copies of the database on a schedule, keeping the newest few. */
export function ScheduledBackups() {
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: ["backups"], queryFn: () => api.get<BackupState>("/backups") });
  const [dir, setDir] = useState<string | null>(null);
  const [passphrase, setPassphrase] = useState("");
  const save = useMutation({
    mutationFn: (body: Record<string, unknown>) => api.put<BackupState>("/backups", body),
    onSuccess: (r) => {
      qc.setQueryData(["backups"], r);
      setDir(null);
      setPassphrase("");
      toast("Backup settings saved");
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const run = useMutation({
    mutationFn: () => api.post<{ name: string }>("/backups/run"),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["backups"] });
      toast("Backup written");
    },
    onError: (e) => {
      qc.invalidateQueries({ queryKey: ["backups"] });
      toast(errorMessage(e), true);
    },
  });

  const s = q.data?.settings;
  return (
    <Card title="Scheduled backups">
      {!s ? (
        <div className="muted">{q.isError ? errorMessage(q.error) : "Loading…"}</div>
      ) : (
        <div className="stack">
          <p className="muted small" style={{ margin: 0 }}>
            Writes an encrypted copy of the database on a schedule and keeps only the newest copies. Keep the passphrase somewhere else too: without it a copy cannot be restored.
          </p>
          <label className="row" style={{ gap: 8 }}>
            <input type="checkbox" checked={s.enabled} onChange={(e) => save.mutate({ enabled: e.target.checked })} disabled={save.isPending} />
            <span>Back up automatically</span>
          </label>
          <div className="grid-2">
            <Field label="How often">
              <select className="select" value={s.interval_hours} onChange={(e) => save.mutate({ interval_hours: Number(e.target.value) })}>
                {!INTERVALS.some((i) => i.hours === s.interval_hours) && <option value={s.interval_hours}>Every {s.interval_hours} hours</option>}
                {INTERVALS.map((i) => (
                  <option key={i.hours} value={i.hours}>
                    {i.label}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Copies to keep" hint="Older copies are deleted after each backup.">
              <input
                className="input"
                type="number"
                min={1}
                max={365}
                value={s.keep}
                onChange={(e) => save.mutate({ keep: Number(e.target.value) })}
              />
            </Field>
          </div>
          <Field label="Folder" hint={s.dir ? "Copies are written to this folder." : `Leave empty to use ${s.dir_resolved || "the data folder"}.`}>
            <div className="row" style={{ gap: 8 }}>
              <input className="input grow" value={dir ?? s.dir} onChange={(e) => setDir(e.target.value)} placeholder={s.dir_resolved} />
              {dir !== null && (
                <Button variant="primary" loading={save.isPending} onClick={() => save.mutate({ dir })}>
                  Save folder
                </Button>
              )}
            </div>
          </Field>
          <Field label={s.passphrase_set ? "Change passphrase" : "Passphrase"} hint="At least 8 characters. Stored encrypted in this database.">
            <div className="row" style={{ gap: 8 }}>
              <input className="input grow" type="password" autoComplete="new-password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} />
              <Button disabled={passphrase.length < 8} loading={save.isPending} onClick={() => save.mutate({ passphrase })}>
                Save
              </Button>
              {s.passphrase_set && (
                <Button variant="ghost" onClick={() => save.mutate({ clear_passphrase: true })}>
                  Remove
                </Button>
              )}
            </div>
          </Field>
          <div className="row" style={{ gap: 8, alignItems: "center", flexWrap: "wrap" }}>
            <Button onClick={() => run.mutate()} disabled={!s.passphrase_set} loading={run.isPending}>
              Back up now
            </Button>
            {s.last_run && <span className="muted small">Last backup {formatDateTime(s.last_run)}</span>}
            {s.enabled && s.next_run && <span className="muted small">· next {formatDateTime(s.next_run)}</span>}
          </div>
          {s.last_error && <Alert tone="warning">Last backup failed: {s.last_error}</Alert>}
          {q.data && q.data.files.length === 0 ? (
            <Empty title="No copies yet" />
          ) : (
            <ul style={{ listStyle: "none", margin: 0, padding: 0 }}>
              {q.data?.files.map((f) => (
                <li key={f.name} className="row small" style={{ gap: 12, padding: "4px 0", justifyContent: "space-between" }}>
                  <span style={{ wordBreak: "break-all" }}>{f.name}</span>
                  <span className="muted">
                    {formatSize(f.size)} · {formatDateTime(f.modified)}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </Card>
  );
}
