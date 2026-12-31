import { useState, type FormEvent } from "react";
import { useMutation } from "@tanstack/react-query";
import { Upload } from "lucide-react";
import { api, errorMessage } from "../../lib/api";
import type { DocumentResult } from "../../lib/types";
import { bytes } from "../../lib/format";
import { Alert, Badge, Button, Card, ExtLink, Loading } from "../../components/ui";
import { KV } from "../../components/results";
import { SaveToPerson, ToolPage } from "../../components/tool";

export default function DocumentTool() {
  const [url, setUrl] = useState("");
  const [name, setName] = useState("");
  const run = useMutation({
    mutationFn: (body: FormData | { url: string }) => api.post<DocumentResult>("/tools/document", body),
  });
  const upload = (f: File | undefined) => {
    if (!f) return;
    setName(f.name);
    const fd = new FormData();
    fd.append("file", f);
    run.mutate(fd);
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (url.trim()) {
      setName(url.trim());
      run.mutate({ url: url.trim() });
    }
  };
  const r = run.data;
  return (
    <ToolPage
      title="Document metadata"
      description="Authors, editors, software, dates and comment authors hidden in PDFs, Word, Excel, PowerPoint and OpenDocument files. Images show EXIF and GPS. The file is read in memory and not stored."
    >
      <div className="row wrap">
        <label className="btn primary">
          <Upload size={15} />
          Upload file…
          <input type="file" hidden accept=".pdf,.docx,.xlsx,.pptx,.odt,.ods,.odp,.doc,image/*" onChange={(e) => upload(e.target.files?.[0])} />
        </label>
        <span className="muted">or</span>
        <form className="row" style={{ flex: "1 1 320px", maxWidth: 520 }} onSubmit={submit}>
          <input className="input grow" placeholder="https://example.com/report.pdf" value={url} onChange={(e) => setUrl(e.target.value)} spellCheck={false} />
          <Button type="submit" disabled={!url.trim()}>
            Fetch
          </Button>
        </form>
      </div>
      {run.isPending && <Loading label="Reading" />}
      {run.isError && <Alert tone="danger">{errorMessage(run.error)}</Alert>}
      {r && (
        <Card title={<span className="row">{name} <Badge>{r.meta.format || r.mime}</Badge> <span className="faint small">{bytes(r.size)}</span></span>}>
          <div className="stack">
            {(r.meta.people.length > 0 || r.meta.software.length > 0) && (
              <div className="stack-sm">
                {r.meta.people.length > 0 && (
                  <div className="row wrap">
                    <strong>People:</strong>
                    {r.meta.people.map((p) => (
                      <Badge key={p} tone="accent">
                        {p}
                      </Badge>
                    ))}
                  </div>
                )}
                {r.meta.software.length > 0 && (
                  <div className="row wrap">
                    <strong>Software:</strong>
                    {r.meta.software.map((p) => (
                      <Badge key={p}>{p}</Badge>
                    ))}
                  </div>
                )}
                {r.meta.people.length > 0 && (
                  <div>
                    <SaveToPerson
                      label="Save names to person"
                      suggestedName={r.meta.people[0]}
                      save={(pid) =>
                        Promise.all(
                          r.meta.people.map((p) =>
                            api.post(`/people/${encodeURIComponent(pid)}/items`, { kind: "other", value: `Document author: ${p}`, source: `Document metadata (${name})`, confidence: 50, status: "suggested", data: {} }),
                          ),
                        )
                      }
                    />
                  </div>
                )}
              </div>
            )}
            {r.image?.gps && (
              <Alert>
                GPS position in file: {r.image.gps.latitude.toFixed(6)}, {r.image.gps.longitude.toFixed(6)}{" "}
                <ExtLink href={`https://www.openstreetmap.org/?mlat=${r.image.gps.latitude}&mlon=${r.image.gps.longitude}#map=16/${r.image.gps.latitude}/${r.image.gps.longitude}`}>Map</ExtLink>
              </Alert>
            )}
            {r.meta.fields.length ? <KV rows={r.meta.fields.map((f) => [f.label, <span className="pre">{f.value}</span>])} /> : <p className="muted">No metadata found. The file may have been cleaned.</p>}
          </div>
        </Card>
      )}
    </ToolPage>
  );
}
