import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation } from "@tanstack/react-query";
import { Search, Upload } from "lucide-react";
import { api, errorMessage, mediaUrl } from "../../lib/api";
import type { SimilarImage } from "../../lib/types";
import { Alert, Button, Card, ExtLink } from "../../components/ui";
import { KV } from "../../components/results";
import { MiniMap } from "../../components/MiniMap";
import { ToolForm, ToolPage } from "../../components/tool";

interface Result {
  meta: { width?: number; height?: number; exif?: Record<string, string>; gps?: { latitude: number; longitude: number; altitude?: number } };
  phash: string;
  similar: SimilarImage[];
  reverse_search: Record<string, string>;
}

interface ImageMatches {
  pages: { url: string; title?: string }[];
  full_matches: string[];
  partial_matches: string[];
}

export default function ImageTool() {
  const [value, setValue] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const run = useMutation({
    mutationFn: (body: FormData | { url: string }) => api.post<Result>("/tools/image", body),
  });
  const fromFile = (f: File) => {
    const fd = new FormData();
    fd.append("file", f);
    setFile(f);
    copies.reset();
    run.mutate(fd);
  };
  const copies = useMutation({
    mutationFn: (body: FormData | { url: string }) => api.post<ImageMatches>("/tools/reverse-image", body),
  });
  const findCopies = () => {
    if (!run.variables) return;
    copies.mutate(run.variables);
  };
  const r = run.data;
  const exif = r?.meta.exif ?? {};
  const gps = r?.meta.gps;
  return (
    <ToolPage
      title="Image analysis"
      description="EXIF metadata and GPS position, matching images already in seekr, and reverse image search. Uploaded images are analyzed in memory and not stored."
    >
      <ToolForm
        value={value}
        onChange={setValue}
        onSubmit={(u) => {
          // No preview for URLs: the browser would fetch the image directly,
          // bypassing seekr's proxy and revealing your IP to the image host.
          setFile(null);
          copies.reset();
          run.mutate({ url: u });
        }}
        placeholder="Image URL"
        button="Analyze"
        inputMode="url"
        loading={run.isPending}
      >
        <Button icon={<Upload />} onClick={() => fileRef.current?.click()}>
          Upload…
        </Button>
        <input
          ref={fileRef}
          type="file"
          accept="image/png,image/jpeg,image/gif,image/webp"
          hidden
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) fromFile(f);
            e.target.value = "";
          }}
        />
      </ToolForm>
      {run.isError && <Alert tone="danger">{errorMessage(run.error)}</Alert>}
      {r && (
        <div className="grid-2">
          <Card title="Metadata">
            <div className="stack-sm">
              {file && <FilePreview file={file} />}
              <KV
                rows={[
                  ["Size", r.meta.width ? `${r.meta.width} × ${r.meta.height}` : ""],
                  ["Camera", [exif.make, exif.model].filter(Boolean).join(" ")],
                  ["Lens", exif.lens],
                  ["Taken", exif.taken],
                  ["Software", exif.software],
                  ["Artist", exif.artist],
                  ["Copyright", exif.copyright],
                  ["Serial", exif.body_serial],
                  ["Description", exif.description || exif.user_comment],
                  ["GPS", gps ? `${gps.latitude}, ${gps.longitude}${gps.altitude ? ` (${gps.altitude} m)` : ""}` : ""],
                  ["Hash", <code key="h">{r.phash}</code>],
                ]}
              />
              {!Object.keys(exif).length && <p className="small muted">No EXIF metadata. Most social networks strip it on upload; originals from email or cloud shares often keep it.</p>}
              {gps && <MiniMap lat={gps.latitude} lon={gps.longitude} label="Photo location" />}
            </div>
          </Card>
          <div className="stack">
            <Card title="Similar images in seekr">
              {r.similar.length === 0 ? (
                <p className="muted small">No visually similar images among stored media.</p>
              ) : (
                <div className="stack-sm">
                  {r.similar.map((s) => (
                    <Link key={s.media_id} to={`/people/${s.person_id}?tab=media`} className="row" style={{ gap: 8 }}>
                      <img src={mediaUrl(s.media_id)} alt="" style={{ width: 48, height: 48, objectFit: "cover", borderRadius: 4 }} />
                      <span>
                        {s.person_name}
                        <br />
                        <span className="small faint">{s.distance === 0 ? "identical" : `distance ${s.distance} of 64`}</span>
                      </span>
                    </Link>
                  ))}
                </div>
              )}
            </Card>
            <Card title="Reverse image search">
              <div className="stack-sm">
                <div>
                  <Button icon={<Search />} loading={copies.isPending} onClick={findCopies}>
                    Find copies on the web
                  </Button>
                </div>
                <p className="small muted">Sends the picture to Google Cloud Vision, with the key from Settings.</p>
                {copies.isError && <Alert tone="danger">{errorMessage(copies.error)}</Alert>}
                {copies.data && <Copies m={copies.data} />}
                <div className="row wrap">
                  {Object.entries(r.reverse_search).map(([n, u]) => (
                    <ExtLink key={n} href={u}>
                      {n}
                    </ExtLink>
                  ))}
                </div>
                <p className="small muted">
                  {value && !file ? "The links pass the image URL to each engine." : "For uploads, open an engine and upload the file there."} Face
                  recognition engines are deliberately not included.
                </p>
              </div>
            </Card>
          </div>
        </div>
      )}
    </ToolPage>
  );
}

function Copies({ m }: { m: ImageMatches }) {
  const onPages = m.pages.length > 0;
  const files = [...m.full_matches, ...m.partial_matches];
  if (!onPages && !files.length) return <p className="small muted">No copies of this picture found.</p>;
  return (
    <ul className="small" style={{ margin: 0, paddingLeft: 18 }}>
      {m.pages.map((p) => (
        <li key={p.url} className="break">
          <ExtLink href={p.url}>{p.title || p.url}</ExtLink>
          {p.title && <div className="faint">{p.url}</div>}
        </li>
      ))}
      {!onPages &&
        files.map((u) => (
          <li key={u} className="break">
            <ExtLink href={u}>{u}</ExtLink>
          </li>
        ))}
    </ul>
  );
}

/**
 * Draws an uploaded image into a canvas. The file's bytes are decoded by the
 * browser; no URL or markup derived from the file is put into the page.
 */
function FilePreview({ file }: { file: File }) {
  const ref = useRef<HTMLCanvasElement>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let bmp: ImageBitmap | undefined;
    let cancelled = false;
    setFailed(false);
    createImageBitmap(file)
      .then((b) => {
        bmp = b;
        const c = ref.current;
        if (cancelled || !c) return;
        const scale = Math.min(1, 520 / b.width, 260 / b.height);
        c.width = Math.max(1, Math.round(b.width * scale));
        c.height = Math.max(1, Math.round(b.height * scale));
        c.getContext("2d")?.drawImage(b, 0, 0, c.width, c.height);
      })
      .catch(() => !cancelled && setFailed(true));
    return () => {
      cancelled = true;
      bmp?.close();
    };
  }, [file]);
  if (failed) return null;
  return <canvas ref={ref} style={{ maxWidth: "100%", borderRadius: 6, alignSelf: "start" }} aria-label={`Preview of ${file.name}`} />;
}
