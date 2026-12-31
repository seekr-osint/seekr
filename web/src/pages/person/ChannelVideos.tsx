import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Play, Save, Square, Trash } from "lucide-react";
import { api, enc, errorMessage } from "../../lib/api";
import type { Account, ChannelOptions, ChannelState, ChannelVideo } from "../../lib/types";
import { bytes, formatDate, relativeTime } from "../../lib/format";
import { Alert, Badge, Button, Dialog, ExtLink, Field, Loading, useConfirm, useToast } from "../../components/ui";

export function isYouTube(a: Account) {
  return a.service.toLowerCase() === "youtube" || /^https?:\/\/(www\.|m\.)?youtube\.com\/(@|channel\/|c\/|user\/)/i.test(a.url);
}

function length(sec: number) {
  if (!sec) return "";
  const s = Math.round(sec);
  const h = Math.floor(s / 3600);
  const pad = (n: number) => String(n).padStart(2, "0");
  return h ? `${h}:${pad(Math.floor((s % 3600) / 60))}:${pad(s % 60)}` : `${Math.floor(s / 60)}:${pad(s % 60)}`;
}

const numbers: { key: "max_videos" | "max_mb" | "max_total_mb" | "max_minutes"; label: string; max: number }[] = [
  { key: "max_videos", label: "Newest videos to look at", max: 500 },
  { key: "max_mb", label: "Max. size per video (MB)", max: 10000 },
  { key: "max_total_mb", label: "Max. size of all videos (MB)", max: 1000000 },
  { key: "max_minutes", label: "Max. length per video (minutes)", max: 1440 },
];

export function ChannelVideosDialog({ account, onClose }: { account: Account; onClose: () => void }) {
  const base = `/accounts/${enc(account.id)}/videos`;
  const key = ["channel-videos", account.id];
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [opts, setOpts] = useState<ChannelOptions | null>(null);
  const [auto, setAuto] = useState(false);
  const [playing, setPlaying] = useState("");
  const q = useQuery({ queryKey: key, queryFn: () => api.get<ChannelState>(base), refetchInterval: (s) => (s.state.data?.run ? 1500 : false) });
  const d = q.data;
  useEffect(() => {
    if (d && !opts) {
      setOpts(d.job.options);
      setAuto(d.job.auto);
    }
  }, [d, opts]);
  const onError = (e: unknown) => toast(errorMessage(e), true);
  const reload = () => qc.invalidateQueries({ queryKey: key });
  const save = () => api.put<ChannelState>(base, { options: opts!, auto });
  const changed = !!d && !!opts && (auto !== d.job.auto || JSON.stringify(opts) !== JSON.stringify(d.job.options));
  const saveOnly = useMutation({
    mutationFn: save,
    onSuccess: () => {
      reload();
      toast(auto ? "Saved. New videos are downloaded automatically." : "Saved");
    },
    onError,
  });
  const run = useMutation({
    mutationFn: async () => {
      if (changed) await save();
      await api.post(`${base}/run`);
    },
    onSettled: reload,
    onError,
  });
  const stop = useMutation({ mutationFn: () => api.post(`${base}/stop`), onSuccess: reload, onError });
  const del = useMutation({ mutationFn: (id: string) => api.del(`${base}/${enc(id)}`), onSuccess: reload, onError });

  const saved = d?.videos.filter((v) => v.status === "saved") ?? [];
  const skipped = d?.videos.filter((v) => v.status === "skipped") ?? [];
  const valid = !!opts && numbers.every((n) => opts[n.key] >= 1 && opts[n.key] <= n.max) && opts.every_hours >= 6 && opts.every_hours <= 720;
  const file = (v: ChannelVideo) => `/api${base}/${enc(v.id)}/file`;

  return (
    <Dialog title={`${account.display_name || account.username}: videos`} onClose={onClose} wide>
      {q.isError ? (
        <Alert tone="danger">{errorMessage(q.error)}</Alert>
      ) : !d || !opts ? (
        <Loading />
      ) : (
        <div className="stack">
          {!d.yt_dlp && (
            <Alert tone="warning">
              yt-dlp is not installed on the server. Install it with <code>pipx install "yt-dlp[default]"</code>.
            </Alert>
          )}
          {d.yt_dlp && !d.ffmpeg && <Alert tone="warning">ffmpeg is not installed on the server, so most videos are only available in low quality.</Alert>}
          <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(210px, 1fr))", gap: 12 }}>
            {numbers.map((n) => (
              <Field key={n.key} label={n.label}>
                <input className="input" type="number" min={1} max={n.max} value={opts[n.key] || ""} onChange={(e) => setOpts({ ...opts, [n.key]: Math.floor(Number(e.target.value)) })} />
              </Field>
            ))}
            <Field label="Quality">
              <select className="select" value={opts.quality} onChange={(e) => setOpts({ ...opts, quality: e.target.value })}>
                <option value="audio">Sound only</option>
                {["360", "480", "720", "1080"].map((h) => (
                  <option key={h} value={h}>
                    Up to {h}p
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Uploaded since (optional)">
              <input className="input" type="date" value={opts.since} onChange={(e) => setOpts({ ...opts, since: e.target.value })} />
            </Field>
          </div>
          <label className="row">
            <input type="checkbox" checked={opts.shorts} onChange={(e) => setOpts({ ...opts, shorts: e.target.checked })} />
            Include Shorts
          </label>
          <div className="row wrap">
            <label className="row">
              <input type="checkbox" checked={auto} onChange={(e) => setAuto(e.target.checked)} />
              Download new videos automatically, every
            </label>
            <input
              className="input"
              type="number"
              min={6}
              max={720}
              style={{ width: 80 }}
              aria-label="Hours between checks"
              disabled={!auto}
              value={opts.every_hours || ""}
              onChange={(e) => setOpts({ ...opts, every_hours: Math.floor(Number(e.target.value)) })}
            />
            hours
          </div>
          <div className="row wrap">
            {d.run ? (
              <>
                <Button icon={<Square />} onClick={() => stop.mutate()} loading={stop.isPending}>
                  Stop
                </Button>
                <span className="small muted">
                  {d.run.state}
                  {d.run.total > 0 && ` (${d.run.done + 1} of ${d.run.total})`}
                </span>
              </>
            ) : (
              <>
                <Button variant="primary" icon={<Download />} disabled={!valid || !d.yt_dlp} loading={run.isPending} onClick={() => run.mutate()}>
                  Download now
                </Button>
                <Button icon={<Save />} disabled={!valid || !changed} loading={saveOnly.isPending} onClick={() => saveOnly.mutate()}>
                  Save options
                </Button>
                {d.job.last_run && (
                  <span className="small muted">
                    Last run {relativeTime(d.job.last_run)}: {d.job.last_note || "nothing downloaded"}
                  </span>
                )}
              </>
            )}
          </div>
          {!d.run && d.job.last_error && <Alert tone="danger">{d.job.last_error}</Alert>}

          {saved.length > 0 && (
            <div className="stack-sm">
              <h3 style={{ margin: 0 }}>
                Saved ({saved.length}, {bytes(saved.reduce((n, v) => n + v.size, 0))})
              </h3>
              {saved.map((v) => (
                <div key={v.id} className="card card-body stack-sm">
                  <div className="row wrap">
                    <div className="grow" style={{ minWidth: 200 }}>
                      <ExtLink href={v.url}>{v.title || v.video_id}</ExtLink>
                      <div className="small muted" title={`SHA-256 ${v.sha256}`}>
                        {[v.uploaded && formatDate(v.uploaded), length(v.duration_seconds), bytes(v.size)].filter(Boolean).join(" · ")}
                      </div>
                    </div>
                    <Button size="sm" variant="ghost" iconOnly icon={<Play />} title={playing === v.id ? "Close player" : "Play"} onClick={() => setPlaying(playing === v.id ? "" : v.id)} />
                    <a className="btn sm ghost icon" href={`${file(v)}?download=1`} title="Save to your computer" aria-label="Save to your computer">
                      <Download />
                    </a>
                    <Button
                      size="sm"
                      variant="ghost"
                      iconOnly
                      icon={<Trash />}
                      title="Delete"
                      onClick={async () => {
                        if (await confirm({ title: `Delete "${v.title}"?`, body: <p className="muted">The file is removed and the video is not downloaded again.</p>, confirm: "Delete", danger: true })) del.mutate(v.id);
                      }}
                    />
                  </div>
                  {playing === v.id && <video src={file(v)} controls autoPlay style={{ width: "100%", maxHeight: 420 }} />}
                </div>
              ))}
            </div>
          )}
          {skipped.length > 0 && (
            <details>
              <summary className="small muted">Not downloaded ({skipped.length})</summary>
              <div className="stack-sm" style={{ marginTop: 8 }}>
                {skipped.map((v) => (
                  <div key={v.id} className="row wrap small">
                    <ExtLink href={v.url}>{v.title || v.video_id}</ExtLink>
                    <Badge>{v.note}</Badge>
                  </div>
                ))}
              </div>
              <p className="small muted">Changed options are applied to these videos on the next run.</p>
            </details>
          )}
        </div>
      )}
    </Dialog>
  );
}
