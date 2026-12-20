import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Camera, Download, FileCode, Image as ImageIcon, Trash } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import type { Evidence } from "../lib/types";
import { bytes, formatDateTime } from "../lib/format";
import { Badge, Button, CopyButton, Dialog, Empty, ExtLink, Field, useConfirm, useToast } from "./ui";

/** Captures a web page as evidence for a case and/or person. */
export function CaptureDialog({ caseId, personId, onClose, initialUrl = "" }: { caseId?: string; personId?: string; onClose: () => void; initialUrl?: string }) {
  const [url, setUrl] = useState(initialUrl);
  const [note, setNote] = useState("");
  const [shot, setShot] = useState(true);
  const qc = useQueryClient();
  const toast = useToast();
  const run = useMutation({
    mutationFn: () => api.post<Evidence>("/evidence", { url: url.trim(), case_id: caseId ?? "", person_id: personId ?? "", note, screenshot: shot }),
    onSuccess: (e) => {
      qc.invalidateQueries({ queryKey: ["evidence"] });
      qc.invalidateQueries({ queryKey: ["case"] });
      toast(e.note.includes("screenshot failed") ? "Page captured (screenshot failed)" : "Page captured", e.note.includes("screenshot failed"));
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Dialog
      title="Capture page"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" icon={<Camera />} loading={run.isPending} disabled={!/^https?:\/\/\S+/.test(url.trim())} onClick={() => run.mutate()}>
            Capture
          </Button>
        </>
      }
    >
      <div className="stack">
        <p className="muted small">
          seekr downloads the page, stores its HTML with a SHA-256 hash and the capture time, and optionally takes a screenshot with a local Chromium-based browser. Requests use
          the case's proxy if one is set.
        </p>
        <Field label="URL">
          <input className="input" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://…" autoFocus />
        </Field>
        <Field label="Note" hint="Why this page matters.">
          <textarea className="textarea" value={note} onChange={(e) => setNote(e.target.value)} rows={3} />
        </Field>
        <label className="row">
          <input type="checkbox" checked={shot} onChange={(e) => setShot(e.target.checked)} /> Take a screenshot
        </label>
      </div>
    </Dialog>
  );
}

export function EvidenceList({ items, canEdit = true, showPerson }: { items: Evidence[]; canEdit?: boolean; showPerson?: boolean }) {
  const [view, setView] = useState<Evidence | null>(null);
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const del = useMutation({
    mutationFn: (id: string) => api.del(`/evidence/${enc(id)}`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["evidence"] });
      qc.invalidateQueries({ queryKey: ["case"] });
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  if (items.length === 0)
    return (
      <Empty icon={<Camera />} title="No captures yet">
        Capture profile pages and posts to preserve them with a hash and timestamp.
      </Empty>
    );
  return (
    <>
      <div className="list">
        {items.map((e) => (
          <div key={e.id} className="list-item" style={{ alignItems: "flex-start" }}>
            {e.has_screenshot ? (
              <button className="evidence-thumb" onClick={() => setView(e)} title="View screenshot">
                <img src={`/api/evidence/${enc(e.id)}/screenshot`} alt="" loading="lazy" />
              </button>
            ) : (
              <div className="evidence-thumb empty">
                <FileCode />
              </div>
            )}
            <div className="grow" style={{ minWidth: 0 }}>
              <div className="row wrap" style={{ gap: 6 }}>
                <strong className="truncate">{e.title || e.url}</strong>
                <Badge tone={e.status_code < 400 ? "success" : "danger"}>HTTP {e.status_code}</Badge>
                {showPerson && e.person_name && <Badge>{e.person_name}</Badge>}
              </div>
              <div className="small truncate">
                <ExtLink href={e.url}>{e.url}</ExtLink>
              </div>
              {e.note && <div className="small" style={{ whiteSpace: "pre-wrap", marginTop: 4 }}>{e.note}</div>}
              <div className="small faint" style={{ marginTop: 4 }}>
                {formatDateTime(e.captured_at)} by {e.captured_by} · {bytes(e.html_size)} · SHA-256 <code title={e.html_sha256}>{e.html_sha256.slice(0, 16)}…</code>{" "}
                <CopyButton text={e.html_sha256} />
              </div>
            </div>
            <div className="actions row">
              <a className="btn sm ghost icon" href={`/api/evidence/${enc(e.id)}/html`} title="Download captured HTML">
                <Download />
              </a>
              {e.has_screenshot && <Button size="sm" variant="ghost" iconOnly icon={<ImageIcon />} title="Screenshot" onClick={() => setView(e)} />}
              {canEdit && (
                <Button
                  size="sm"
                  variant="ghost"
                  iconOnly
                  icon={<Trash />}
                  title="Delete capture"
                  onClick={async () => {
                    if (await confirm({ title: "Delete this capture?", body: <p className="muted">The stored HTML and screenshot are deleted.</p>, confirm: "Delete", danger: true }))
                      del.mutate(e.id);
                  }}
                />
              )}
            </div>
          </div>
        ))}
      </div>
      {view && (
        <Dialog title={view.title || view.url} onClose={() => setView(null)} wide>
          <div className="stack-sm">
            <div className="small muted">
              Screenshot SHA-256 <code>{view.screenshot_sha256}</code>
            </div>
            <img src={`/api/evidence/${enc(view.id)}/screenshot`} alt="" style={{ width: "100%", border: "1px solid var(--border)", borderRadius: 6 }} />
          </div>
        </Dialog>
      )}
    </>
  );
}
