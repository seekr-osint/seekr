import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, errorMessage } from "../lib/api";
import { Alert, Button, Card, Field, useToast } from "./ui";

type Preview = {
  headers: string[];
  rows: string[][];
  total_rows: number;
  suggested: Record<string, string>;
  has_name: boolean;
  item_kinds: string[];
  profile_fields: string[];
};

type Result = {
  dry_run: boolean;
  created: number;
  merged: number;
  skipped: number;
  items: number;
  errors: { line: number; message: string }[];
};

const PROFILE_LABELS: Record<string, string> = {
  name: "Name",
  aliases: "Aliases (separate with ;)",
  gender: "Gender",
  birthday: "Birthday",
  nationality: "Nationality",
  civil_status: "Civil status",
  summary: "Summary",
  tags: "Tags (separate with ;)",
};

/** Import people from a spreadsheet export: pick the columns, check, then import. */
export function CSVImport() {
  const qc = useQueryClient();
  const toast = useToast();
  const [file, setFile] = useState<File | null>(null);
  const [preview, setPreview] = useState<Preview | null>(null);
  const [mapping, setMapping] = useState<Record<string, string>>({});
  const [duplicates, setDuplicates] = useState<"skip" | "merge">("skip");
  const [result, setResult] = useState<Result | null>(null);
  const [dryRun, setDryRun] = useState(false);

  const load = useMutation({
    mutationFn: (f: File) => {
      const fd = new FormData();
      fd.append("file", f);
      return api.post<Preview>("/import/csv/preview", fd);
    },
    onSuccess: (p) => {
      setPreview(p);
      setMapping(p.suggested);
      setResult(null);
    },
    onError: (e) => {
      setPreview(null);
      toast(errorMessage(e), true);
    },
  });

  const run = useMutation({
    mutationFn: (dry: boolean) => {
      const fd = new FormData();
      fd.append("file", file!);
      fd.append("mapping", JSON.stringify(mapping));
      fd.append("duplicates", duplicates);
      if (dry) fd.append("dry_run", "true");
      return api.post<Result>("/import/csv", fd);
    },
    onSuccess: (r, dry) => {
      setResult(r);
      setDryRun(dry);
      if (!dry) {
        qc.invalidateQueries();
        toast(`Imported ${r.created} people${r.merged ? `, merged ${r.merged}` : ""}${r.skipped ? `, skipped ${r.skipped}` : ""}`);
      }
    },
    onError: (e) => toast(errorMessage(e), true),
  });

  const hasName = Object.values(mapping).includes("name");
  const options = preview
    ? [
        { value: "", label: "Ignore this column" },
        ...preview.profile_fields.map((f) => ({ value: f, label: PROFILE_LABELS[f] ?? f })),
        ...preview.item_kinds.map((k) => ({ value: `item:${k}`, label: `Identifier: ${k}` })),
      ]
    : [];

  return (
    <Card title="Import people from CSV">
      <div className="stack">
        <p className="muted small" style={{ margin: 0 }}>
          Works with exports from spreadsheets and other tools. The first row holds the column names. Choose what each column means, check the result, then import. A person with the same name is skipped, or merged if you choose that.
        </p>
        <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
          <input
            className="file-input"
            type="file"
            accept=".csv,.tsv,text/csv"
            onChange={(e) => {
              const f = e.target.files?.[0] ?? null;
              setFile(f);
              setPreview(null);
              setResult(null);
              if (f) load.mutate(f);
            }}
          />
          {load.isPending && <span className="muted small">Reading…</span>}
        </div>

        {preview && (
          <div className="stack">
            {!preview.has_name && <Alert tone="warning">Choose which column holds the name.</Alert>}
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    {preview.headers.map((h, i) => (
                      <th key={i} style={{ minWidth: 150 }}>
                        <div className="small muted" style={{ marginBottom: 4 }}>{h || `column ${i + 1}`}</div>
                        <select className="select" value={mapping[String(i)] ?? ""} onChange={(e) => setMapping({ ...mapping, [String(i)]: e.target.value })}>
                          {options.map((o) => (
                            <option key={o.value} value={o.value}>
                              {o.label}
                            </option>
                          ))}
                        </select>
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {preview.rows.map((row, r) => (
                    <tr key={r}>
                      {preview.headers.map((_, i) => (
                        <td key={i} className="muted small" style={{ maxWidth: 200, overflow: "hidden", textOverflow: "ellipsis" }}>
                          {row[i] ?? ""}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <p className="muted small" style={{ margin: 0 }}>
              {preview.total_rows} rows in the file{preview.total_rows > preview.rows.length ? `, first ${preview.rows.length} shown` : ""}.
            </p>
            <Field label="Someone already in seekr with the same name">
              <select className="select" value={duplicates} onChange={(e) => setDuplicates(e.target.value as "skip" | "merge")} style={{ maxWidth: 360 }}>
                <option value="skip">Skip the row</option>
                <option value="merge">Add its identifiers to that person</option>
              </select>
            </Field>
            <div className="row" style={{ gap: 8 }}>
              <Button disabled={!hasName} loading={run.isPending && dryRun} onClick={() => run.mutate(true)}>
                Check first
              </Button>
              <Button variant="primary" disabled={!hasName} loading={run.isPending && !dryRun} onClick={() => run.mutate(false)}>
                Import
              </Button>
            </div>
            {result && (
              <Alert tone={result.errors.length ? "warning" : "info"}>
                {result.dry_run ? "Check only, nothing was imported: " : "Done: "}
                {result.created} new, {result.merged} merged, {result.skipped} skipped, {result.items} identifiers.
                {result.errors.length > 0 && (
                  <ul style={{ margin: "6px 0 0", paddingLeft: 18 }}>
                    {result.errors.slice(0, 10).map((e, i) => (
                      <li key={i}>
                        Line {e.line}: {e.message}
                      </li>
                    ))}
                    {result.errors.length > 10 && <li>and {result.errors.length - 10} more</li>}
                  </ul>
                )}
              </Alert>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}
