import { useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Archive, Download, FileText, Trash, Upload } from "lucide-react";
import { api, enc, errorMessage } from "../lib/api";
import { bytes, formatDateTime } from "../lib/format";
import { Badge, Button, Card, Dialog, Empty, Field, Loading, useConfirm, useToast } from "./ui";

export type FileInfo = {
  id: string;
  person_id?: string;
  case_id?: string;
  name: string;
  mime: string;
  kind: string;
  size: number;
  sha256: string;
  caption: string;
  has_text: boolean;
  uploaded_by: string;
  created_at: string;
};

type FileDetails = {
  file: FileInfo;
  entries?: { name: string; size: number; kind: string }[];
  entries_error?: string;
};

type FileText = {
  name: string;
  entry: string;
  kind: string;
  mime: string;
  total_chars: number;
  offset: number;
  text: string;
  more: boolean;
  note?: string;
};

const KIND_LABEL: Record<string, string> = {
  text: "text",
  pdf: "PDF",
  office: "document",
  archive: "archive",
  image: "image",
  binary: "file",
};

// Text shown in the viewer; the AI reads the rest in parts through read_file.
const VIEW_CHARS = 60000;

function basePath(owner: "person" | "case", id: string) {
  return `/${owner === "person" ? "people" : "cases"}/${enc(id)}/files`;
}

/** Files attached to a person or a case: upload, read, download and delete. */
export function FilesPanel({ owner, id, canEdit }: { owner: "person" | "case"; id: string; canEdit: boolean }) {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const fileRef = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);
  const [open, setOpen] = useState<FileInfo | null>(null);
  const key = ["files", owner, id];
  const list = useQuery({ queryKey: key, queryFn: () => api.get<FileInfo[]>(basePath(owner, id)) });

  const upload = useMutation({
    mutationFn: async (files: File[]) => {
      const fd = new FormData();
      for (const f of files) fd.append("file", f);
      return api.post<FileInfo[]>(basePath(owner, id), fd);
    },
    onSuccess: (saved) => {
      qc.invalidateQueries({ queryKey: key });
      toast(saved.length === 1 ? `Uploaded ${saved[0].name}` : `Uploaded ${saved.length} files`);
    },
    onError: (e) => {
      qc.invalidateQueries({ queryKey: key });
      toast(errorMessage(e), true);
    },
  });

  const remove = useMutation({
    mutationFn: (f: FileInfo) => api.del(`${basePath(owner, id)}/${enc(f.id)}`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: key });
      setOpen(null);
      toast("Deleted");
    },
    onError: (e) => toast(errorMessage(e), true),
  });

  const onDelete = async (f: FileInfo) => {
    if (await confirm({ title: `Delete ${f.name}?`, body: <p className="muted">The file and its extracted text are removed. This cannot be undone.</p>, confirm: "Delete", danger: true }))
      remove.mutate(f);
  };

  const handle = (fl: FileList | null) => {
    const files = Array.from(fl ?? []);
    if (files.length && canEdit) upload.mutate(files);
  };

  const files = list.data ?? [];

  return (
    <Card
      title={`Files${files.length ? ` (${files.length})` : ""}`}
      actions={
        canEdit && (
          <Button size="sm" icon={<Upload size={14} />} loading={upload.isPending} onClick={() => fileRef.current?.click()}>
            Upload
          </Button>
        )
      }
      bodyless
    >
      <div
        onDragOver={(e) => {
          if (!canEdit) return;
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          handle(e.dataTransfer.files);
        }}
        style={{ outline: dragging ? "2px dashed var(--accent)" : "none", outlineOffset: -4, minHeight: 80 }}
      >
        <input ref={fileRef} type="file" multiple hidden onChange={(e) => { handle(e.target.files); e.target.value = ""; }} />
        {list.isLoading && <Loading />}
        {list.isError && <div className="card-body muted">{errorMessage(list.error)}</div>}
        {list.data && files.length === 0 && (
          <Empty icon={<FileText size={28} />} title="No files yet">
            {canEdit
              ? "Drop CVs, PDFs, Word or spreadsheet files, text exports or zip archives here. The AI can read their text."
              : "Nothing has been uploaded."}
          </Empty>
        )}
        {files.length > 0 && (
          <table className="table">
            <thead>
              <tr>
                <th>Name</th>
                <th>Type</th>
                <th>Size</th>
                <th>Caption</th>
                <th>Added</th>
                <th style={{ width: 96 }} />
              </tr>
            </thead>
            <tbody>
              {files.map((f) => (
                <tr key={f.id} className="clickable" onClick={() => setOpen(f)}>
                  <td style={{ wordBreak: "break-all" }}>
                    {f.kind === "archive" ? <Archive size={14} style={{ verticalAlign: "-2px", marginRight: 6 }} /> : null}
                    {f.name}
                  </td>
                  <td>
                    <Badge>{KIND_LABEL[f.kind] ?? f.kind}</Badge>
                    {!f.has_text && f.kind !== "archive" && <span className="faint" style={{ marginLeft: 6, fontSize: 12 }}>no text</span>}
                  </td>
                  <td>{bytes(f.size)}</td>
                  <td className="muted">{f.caption}</td>
                  <td className="muted" style={{ whiteSpace: "nowrap" }}>
                    {formatDateTime(f.created_at)}
                    {f.uploaded_by ? ` · ${f.uploaded_by}` : ""}
                  </td>
                  <td onClick={(e) => e.stopPropagation()}>
                    <div style={{ display: "flex", gap: 4, justifyContent: "flex-end" }}>
                      <a className="btn icon" href={`/api${basePath(owner, id)}/${enc(f.id)}/download`} title="Download" download={f.name}>
                        <Download size={14} />
                      </a>
                      {canEdit && (
                        <Button iconOnly variant="ghost" title="Delete" icon={<Trash size={14} />} onClick={() => onDelete(f)} />
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      {open && (
        <FileViewer
          owner={owner}
          ownerId={id}
          file={open}
          canEdit={canEdit}
          onClose={() => setOpen(null)}
          onDelete={() => onDelete(open)}
          onSaved={(f) => {
            setOpen(f);
            qc.invalidateQueries({ queryKey: key });
          }}
        />
      )}
    </Card>
  );
}

function FileViewer({
  owner,
  ownerId,
  file,
  canEdit,
  onClose,
  onDelete,
  onSaved,
}: {
  owner: "person" | "case";
  ownerId: string;
  file: FileInfo;
  canEdit: boolean;
  onClose: () => void;
  onDelete: () => void;
  onSaved: (f: FileInfo) => void;
}) {
  const toast = useToast();
  const base = `${basePath(owner, ownerId)}/${enc(file.id)}`;
  const details = useQuery({ queryKey: ["file", owner, ownerId, file.id], queryFn: () => api.get<FileDetails>(base) });
  const [entry, setEntry] = useState("");
  const isArchive = file.kind === "archive";
  const text = useQuery({
    queryKey: ["file-text", owner, ownerId, file.id, entry],
    queryFn: () => api.get<FileText>(`${base}/text?max_chars=${VIEW_CHARS}${entry ? `&entry=${enc(entry)}` : ""}`),
    enabled: !isArchive || entry !== "",
  });
  const [caption, setCaption] = useState(file.caption);
  const saveCaption = useMutation({
    mutationFn: () => api.put<FileInfo>(base, { caption }),
    onSuccess: (f) => {
      onSaved(f);
      toast("Saved");
    },
    onError: (e) => toast(errorMessage(e), true),
  });

  return (
    <Dialog
      title={file.name}
      onClose={onClose}
      wide
      footer={
        <>
          <a className="btn" href={`/api${base}/download`} download={file.name}>
            <Download size={14} /> Download
          </a>
          {canEdit && (
            <Button variant="danger" onClick={onDelete}>
              Delete
            </Button>
          )}
        </>
      }
    >
      <div className="stack">
        <div className="muted" style={{ fontSize: 13 }}>
          {KIND_LABEL[file.kind] ?? file.kind} · {file.mime || "unknown type"} · {bytes(file.size)} · added {formatDateTime(file.created_at)}
          {file.uploaded_by ? ` by ${file.uploaded_by}` : ""}
        </div>
        {canEdit ? (
          <Field label="Caption">
            <div style={{ display: "flex", gap: 8 }}>
              <input value={caption} onChange={(e) => setCaption(e.target.value)} maxLength={300} placeholder="What this file is, where it came from" />
              <Button onClick={() => saveCaption.mutate()} loading={saveCaption.isPending} disabled={caption === file.caption}>
                Save
              </Button>
            </div>
          </Field>
        ) : (
          file.caption && <div>{file.caption}</div>
        )}

        {isArchive && (
          <div>
            <div className="label" style={{ marginBottom: 6 }}>Files in the archive</div>
            {details.isLoading && <Loading />}
            {details.data?.entries_error && <div className="muted">{details.data.entries_error}</div>}
            {details.data?.entries && details.data.entries.length === 0 && <div className="muted">The archive is empty.</div>}
            {details.data?.entries && details.data.entries.length > 0 && (
              <div className="stack" style={{ gap: 4, maxHeight: 220, overflow: "auto" }}>
                {details.data.entries.map((en) => (
                  <button
                    key={en.name}
                    type="button"
                    className={`btn ${entry === en.name ? "primary" : ""}`}
                    style={{ justifyContent: "space-between", textAlign: "left" }}
                    onClick={() => setEntry(en.name)}
                  >
                    <span style={{ wordBreak: "break-all" }}>{en.name}</span>
                    <span className="muted">
                      {KIND_LABEL[en.kind] ?? en.kind} · {bytes(en.size)}
                    </span>
                  </button>
                ))}
              </div>
            )}
          </div>
        )}

        {(!isArchive || entry) && (
          <div>
            {text.isLoading && <Loading />}
            {text.isError && <div className="muted">{errorMessage(text.error)}</div>}
            {text.data && (
              <>
                {text.data.note && <div className="muted">{text.data.note}</div>}
                {text.data.text && (
                  <pre
                    style={{ whiteSpace: "pre-wrap", maxHeight: 420, overflow: "auto", margin: 0, fontSize: 13, lineHeight: 1.5 }}
                  >
                    {text.data.text}
                  </pre>
                )}
                {text.data.more && (
                  <div className="muted" style={{ marginTop: 8, fontSize: 13 }}>
                    Showing the first {VIEW_CHARS.toLocaleString()} of {text.data.total_chars.toLocaleString()} characters. The AI reads the rest with read_file.
                  </div>
                )}
              </>
            )}
          </div>
        )}
      </div>
    </Dialog>
  );
}
