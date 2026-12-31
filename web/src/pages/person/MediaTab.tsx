import { useRef, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router-dom";
import { useExternalTools } from "../tools/ExternalTool";
import type { ExternalRun } from "../../lib/types";
import { Check, Image, Link as LinkIcon, ScanEye, Star, Terminal, Trash, Upload } from "lucide-react";
import { api, enc, errorMessage, mediaUrl } from "../../lib/api";
import type { FaceVerify, MediaInfo, PersonDetail, SavedImage, SimilarImage } from "../../lib/types";
import { KV } from "../../components/results";
import { MiniMap } from "../../components/MiniMap";
import { bytes, formatDateTime } from "../../lib/format";
import { Badge, Button, Dialog, Empty, ExtLink, Field, useConfirm, useToast } from "../../components/ui";
import { useRefreshPerson, useSavePerson } from "./PersonPage";

export function MediaTab({ person }: { person: PersonDetail }) {
  const fileRef = useRef<HTMLInputElement>(null);
  const [fromUrl, setFromUrl] = useState(false);
  const [viewing, setViewing] = useState<MediaInfo | null>(null);
  const [dragging, setDragging] = useState(false);
  const refresh = useRefreshPerson(person.id);
  const toast = useToast();

  const upload = useMutation({
    mutationFn: async (files: File[]) => {
      let dups = 0;
      for (const f of files) {
        const fd = new FormData();
        fd.append("file", f);
        fd.append("caption", f.name.replace(/\.[^.]+$/, ""));
        const r = await api.post<SavedImage>(`/people/${enc(person.id)}/media`, fd);
        if (r.duplicate) dups++;
      }
      return { total: files.length, dups };
    },
    onSuccess: ({ total, dups }) => {
      refresh();
      toast(dups === 0 ? "Uploaded" : dups === total ? "Already saved (same picture)" : `Uploaded; ${dups} already saved`);
    },
    onError: (e) => {
      refresh();
      toast(errorMessage(e), true);
    },
  });
  const handle = (list: FileList | null) => {
    const files = Array.from(list ?? []).filter((f) => f.type.startsWith("image/"));
    if (files.length) upload.mutate(files);
  };

  return (
    <div
      className="stack"
      onDragOver={(e) => {
        e.preventDefault();
        setDragging(true);
      }}
      onDragLeave={() => setDragging(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDragging(false);
        handle(e.dataTransfer.files);
      }}
    >
      <div className="row wrap">
        <Button variant="primary" icon={<Upload />} loading={upload.isPending} onClick={() => fileRef.current?.click()}>
          Upload images
        </Button>
        <Button icon={<LinkIcon />} onClick={() => setFromUrl(true)}>
          From URL
        </Button>
        <span className="muted small">PNG, JPEG, GIF or WebP, up to 20 MB. You can also drop files here.</span>
        <input ref={fileRef} type="file" accept="image/png,image/jpeg,image/gif,image/webp" multiple hidden onChange={(e) => handle(e.target.files)} />
      </div>
      {person.media.length === 0 ? (
        <div className="card" style={dragging ? { borderColor: "var(--accent)", borderStyle: "dashed" } : undefined}>
          <Empty icon={<Image />} title="No media">
            Pictures of the person, documents, screenshots. Saved profile pictures from accounts appear here too.
          </Empty>
        </div>
      ) : (
        <div className="gallery" style={dragging ? { outline: "2px dashed var(--accent)", outlineOffset: 4 } : undefined}>
          {person.media.map((m) => (
            <div key={m.id} className="gallery-item">
              <div className="thumb" onClick={() => setViewing(m)}>
                <img src={mediaUrl(m.id)} alt={m.caption} loading="lazy" />
              </div>
              <div className="caption">
                <span className="truncate grow" style={{ flex: 1 }} title={m.caption}>
                  {m.caption || <span className="faint">No caption</span>}
                </span>
                {(m.meta?.seen_at?.length ?? 0) > 1 && (
                  <Badge title={`Found in ${m.meta.seen_at!.length} places`}>{m.meta.seen_at!.length}×</Badge>
                )}
                {m.review === "pending" && (
                  <Badge title={m.meta?.face_match ? faceVerifyText(m.meta.face_match) : "Discovered picture awaiting review"}>Suggested</Badge>
                )}
                {person.avatar_id === m.id && (
                  <Badge tone="accent" title="Profile picture">
                    <Star size={11} />
                  </Badge>
                )}
              </div>
            </div>
          ))}
        </div>
      )}
      {fromUrl && <UrlDialog personId={person.id} onClose={() => setFromUrl(false)} />}
      {viewing && <MediaDialog person={person} media={viewing} onClose={() => setViewing(null)} />}
    </div>
  );
}

/** Plain-language summary of how a discovered picture matched confirmed photos. */
function faceVerifyText(v: FaceVerify): string {
  if (v.method === "recognition") return `Face recognition: ${Math.round((v.similarity ?? 0) * 100)}% similar to a confirmed photo of this person.`;
  return v.distance === 0 ? "Same face framing as a confirmed photo of this person." : `Face framing distance ${v.distance} of 64 from a confirmed photo.`;
}

function UrlDialog({ personId, onClose }: { personId: string; onClose: () => void }) {
  const [url, setUrl] = useState("");
  const [caption, setCaption] = useState("");
  const refresh = useRefreshPerson(personId);
  const toast = useToast();
  const add = useMutation({
    mutationFn: () => api.post<SavedImage>(`/people/${enc(personId)}/media`, { url, caption }),
    onSuccess: (r) => {
      refresh();
      if (r.duplicate) toast(r.replaced ? "Same picture already saved; kept this larger copy" : "Same picture already saved");
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Dialog
      title="Add image from URL"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!/^https?:\/\//.test(url)} loading={add.isPending} onClick={() => add.mutate()}>
            Download
          </Button>
        </>
      }
    >
      <div className="stack">
        <Field label="Image URL" hint="seekr downloads and stores the image, so it stays available if the original is removed.">
          <input className="input" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://…" autoFocus />
        </Field>
        <Field label="Caption">
          <input className="input" value={caption} onChange={(e) => setCaption(e.target.value)} />
        </Field>
      </div>
    </Dialog>
  );
}

function MediaDialog({ person, media, onClose }: { person: PersonDetail; media: MediaInfo; onClose: () => void }) {
  const [caption, setCaption] = useState(media.caption);
  const refresh = useRefreshPerson(person.id);
  const savePerson = useSavePerson(person.id);
  const toast = useToast();
  const confirm = useConfirm();
  const onErr = (e: unknown) => toast(errorMessage(e), true);
  const saveCaption = useMutation({ mutationFn: () => api.put(`/media/${enc(media.id)}`, { caption }), onSuccess: refresh, onError: onErr });
  const confirmRef = useMutation({
    mutationFn: () => api.post(`/media/${enc(media.id)}/confirm`),
    onSuccess: () => {
      refresh();
      onClose();
    },
    onError: onErr,
  });
  const del = useMutation({
    mutationFn: () => api.del(`/media/${enc(media.id)}`),
    onSuccess: () => {
      refresh();
      onClose();
    },
    onError: onErr,
  });
  const { items: _i, accounts: _a, relations: _r, memberships: _m, media: _media, notes: _n, ...core } = person;
  const isAvatar = person.avatar_id === media.id;
  const navigate = useNavigate();
  const exiftool = useExternalTools().data?.find((t) => t.id === "exiftool" && t.available);
  const runExif = useMutation({
    mutationFn: () => api.post<ExternalRun>("/external/exiftool/run", { media_id: media.id, person_id: person.id }),
    onSuccess: (r) => navigate(`/tools/external?tool=exiftool&run=${enc(r.id)}&person=${enc(person.id)}`),
    onError: onErr,
  });

  return (
    <Dialog title={media.caption || "Image"} onClose={onClose} wide>
      <div className="stack">
        <a href={mediaUrl(media.id)} target="_blank" rel="noreferrer">
          <img className="lightbox" src={mediaUrl(media.id)} alt={media.caption} />
        </a>
        {media.review === "pending" && (
          <div className="card stack-sm" style={{ padding: "8px 12px" }}>
            <strong className="small">Suggested picture — not yet a confirmed reference</strong>
            <p className="small muted" style={{ margin: 0 }}>
              Found by automated discovery. {media.meta?.face_match ? faceVerifyText(media.meta.face_match) : "No face match to this person's confirmed photos was found."} Confirm it
              to trust it as a face reference, or delete it.
            </p>
          </div>
        )}
        <div className="row">
          <input className="input" value={caption} onChange={(e) => setCaption(e.target.value)} placeholder="Caption" />
          <Button disabled={caption === media.caption} loading={saveCaption.isPending} onClick={() => saveCaption.mutate()}>
            Save
          </Button>
        </div>
        <div className="row wrap small muted">
          <span>{media.mime}</span>·<span>{bytes(media.size)}</span>·<span>{formatDateTime(media.created_at)}</span>
          {media.source && (
            <>
              ·<ExtLink href={media.source}>source</ExtLink>
            </>
          )}
        </div>
        <Sightings media={media} />
        <MediaAnalysis media={media} personId={person.id} />
        <div className="row">
          {media.review === "pending" && (
            <Button icon={<Check />} variant="primary" loading={confirmRef.isPending} onClick={() => confirmRef.mutate()} title="Trust this picture as a face reference">
              Confirm
            </Button>
          )}
          <Button icon={<Star />} disabled={isAvatar} loading={savePerson.isPending} onClick={() => savePerson.mutate({ ...core, avatar_id: media.id })}>
            {isAvatar ? "Profile picture" : "Use as profile picture"}
          </Button>
          {exiftool && (
            <Button icon={<Terminal />} loading={runExif.isPending} onClick={() => runExif.mutate()} title="All metadata ExifTool can read">
              Run ExifTool
            </Button>
          )}
          <span className="spacer" />
          <Button
            variant="danger"
            icon={<Trash />}
            onClick={async () => {
              if (await confirm({ title: "Delete this image?", confirm: "Delete", danger: true })) del.mutate();
            }}
          >
            Delete
          </Button>
        </div>
      </div>
    </Dialog>
  );
}

/** Where the picture was found. The same picture is stored once per person. */
function Sightings({ media }: { media: MediaInfo }) {
  const seen = media.meta?.seen_at ?? [];
  if (seen.length === 0) return null;
  return (
    <div className="stack-sm">
      <h3>Found on {seen.length === 1 ? "1 page" : `${seen.length} pages`}</h3>
      {seen.length > 1 && <p className="small muted">The same picture appears in several places, which links these sources.</p>}
      {seen.map((s, i) => (
        <div key={i} className="row wrap small">
          {s.page_url ? <ExtLink href={s.page_url}>{s.page_url}</ExtLink> : s.image_url && <ExtLink href={s.image_url}>{s.image_url}</ExtLink>}
          {s.caption && <span className="muted">{s.caption}</span>}
          <span className="faint">
            {formatDateTime(s.at)}
            {s.by ? ` · ${s.by}` : ""}
          </span>
        </div>
      ))}
    </div>
  );
}

const REVERSE: [string, string][] = [
  ["Google Lens", "https://lens.google.com/uploadbyurl?url="],
  ["Bing", "https://www.bing.com/images/search?view=detailv2&iss=sbi&q=imgurl:"],
  ["Yandex", "https://yandex.com/images/search?rpt=imageview&url="],
  ["TinEye", "https://tineye.com/search?url="],
];

/** EXIF/GPS metadata, similar images in the database and reverse search links. */
function MediaAnalysis({ media, personId }: { media: MediaInfo; personId: string }) {
  const refresh = useRefreshPerson(personId);
  const similar = useQuery({ queryKey: ["media", media.id, "similar"], queryFn: () => api.get<SimilarImage[]>(`/media/${enc(media.id)}/similar`) });
  const analyze = useMutation({ mutationFn: () => api.post(`/media/${enc(media.id)}/analyze`), onSuccess: () => { refresh(); similar.refetch(); } });
  const exif = media.meta?.exif ?? {};
  const gps = media.meta?.gps;
  // Reverse image search needs the image itself, not the page it was on.
  const imageUrl = media.meta?.seen_at?.find((s) => s.image_url)?.image_url || media.source;
  const publicSource = /^https?:\/\//.test(imageUrl);
  const rows: [string, React.ReactNode][] = [
    ["Size", media.meta?.width ? `${media.meta.width} × ${media.meta.height}` : ""],
    ["Camera", [exif.make, exif.model].filter(Boolean).join(" ")],
    ["Lens", exif.lens],
    ["Taken", exif.taken],
    ["Software", exif.software],
    ["Artist", exif.artist],
    ["Copyright", exif.copyright],
    ["Serial", exif.body_serial],
    ["Description", exif.description || exif.user_comment],
    ["GPS", gps ? `${gps.latitude}, ${gps.longitude}${gps.altitude ? ` (${gps.altitude} m)` : ""}` : ""],
  ];
  const hasMeta = rows.some(([, v]) => v);
  return (
    <div className="stack-sm">
      <h3>Metadata</h3>
      {hasMeta ? <KV rows={rows} /> : <p className="small muted">No EXIF metadata (most social networks strip it).{!media.phash && " "}</p>}
      {gps && <MiniMap lat={gps.latitude} lon={gps.longitude} label={media.caption || "Photo location"} />}
      {!media.phash && (
        <div>
          <Button size="sm" icon={<ScanEye />} loading={analyze.isPending} onClick={() => analyze.mutate()}>
            Analyze image
          </Button>
        </div>
      )}
      {similar.data && similar.data.length > 0 && (
        <>
          <h3>Similar images in seekr</h3>
          <div className="row wrap">
            {similar.data.map((s) => (
              <Link key={s.media_id} to={`/people/${s.person_id}?tab=media`} className="row" style={{ gap: 6 }} title={`Distance ${s.distance} (0 = identical)`}>
                <img src={mediaUrl(s.media_id)} alt="" style={{ width: 44, height: 44, objectFit: "cover", borderRadius: 4 }} />
                <span className="small">
                  {s.person_name}
                  <br />
                  <span className="faint">{s.distance === 0 ? "identical" : `distance ${s.distance}`}</span>
                </span>
              </Link>
            ))}
          </div>
        </>
      )}
      <div className="row wrap small">
        <span className="muted">Reverse image search:</span>
        {publicSource
          ? REVERSE.map(([n, u]) => (
              <ExtLink key={n} href={u + encodeURIComponent(imageUrl)}>
                {n}
              </ExtLink>
            ))
          : REVERSE.map(([n]) => (
              <span key={n} className="faint">
                {n}
              </span>
            ))}
        {!publicSource && <span className="faint">(needs a public source URL; download the image and upload it there)</span>}
      </div>
    </div>
  );
}
