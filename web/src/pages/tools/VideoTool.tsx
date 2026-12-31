import { useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Upload } from "lucide-react";
import { api, errorMessage } from "../../lib/api";
import { Alert, Button, Card, CopyButton, ExtLink, Field, Loading } from "../../components/ui";
import { KV } from "../../components/results";
import { ToolForm, ToolPage } from "../../components/tool";

interface Status {
  yt_dlp: boolean;
  ffmpeg: boolean;
  vision: boolean;
  vision_model: string;
  transcription: boolean;
}

interface Result {
  video: { title?: string; description?: string; uploader?: string; uploader_url?: string; upload_date?: string; location?: string; webpage_url?: string };
  duration_seconds: number;
  has_audio: boolean;
  analysis?: string;
  transcript?: { start: number; speaker?: string; text: string }[];
  warnings?: string[];
  frames?: { seconds: number; image: string }[];
}

const clock = (s: number) => `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, "0")}`;
const day = (d?: string) => (d && /^\d{8}$/.test(d) ? `${d.slice(0, 4)}-${d.slice(4, 6)}-${d.slice(6)}` : d);

export default function VideoTool() {
  const [url, setUrl] = useState("");
  const [question, setQuestion] = useState("");
  const fileRef = useRef<HTMLInputElement>(null);
  const status = useQuery({ queryKey: ["video-status"], queryFn: () => api.get<Status>("/tools/video") });
  const run = useMutation({
    mutationFn: (body: FormData | { url: string; question: string }) => api.post<Result>("/tools/video", body),
  });
  const fromFile = (f: File) => {
    const fd = new FormData();
    fd.append("question", question);
    fd.append("file", f);
    run.mutate(fd);
  };
  const st = status.data;
  const r = run.data;
  const transcript = r?.transcript?.map((l) => `[${clock(l.start)}] ${l.speaker ? `Speaker ${l.speaker}: ` : ""}${l.text}`).join("\n") ?? "";
  return (
    <ToolPage
      title="Video analysis"
      description="Downloads a video from Instagram, TikTok, YouTube, X and other sites, writes down what is said and by whom, and looks for where it was filmed. The video is deleted afterwards."
    >
      <ToolForm
        value={url}
        onChange={setUrl}
        onSubmit={(u) => run.mutate({ url: u, question })}
        placeholder="Address of the post or video"
        button="Analyze"
        inputMode="url"
        loading={run.isPending}
      >
        <Button icon={<Upload />} disabled={run.isPending} onClick={() => fileRef.current?.click()}>
          Upload…
        </Button>
        <input
          ref={fileRef}
          type="file"
          accept="video/*"
          hidden
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) fromFile(f);
            e.target.value = "";
          }}
        />
      </ToolForm>
      <Field label="Question (optional)">
        <input className="input" style={{ maxWidth: 640 }} value={question} placeholder='e.g. "Which city is this?" or "What does the second speaker say about their job?"' onChange={(e) => setQuestion(e.target.value)} />
      </Field>
      {st && !st.ffmpeg && <Alert tone="warning">ffmpeg is not installed on the server. Video analysis needs it.</Alert>}
      {st && st.ffmpeg && !st.yt_dlp && <Alert tone="warning">yt-dlp is not installed on the server, so only uploaded files can be analyzed.</Alert>}
      {st && (!st.vision || !st.transcription) && (
        <Alert>
          {!st.vision ? "No AI model is set, so videos are not analyzed. " : "No speech-to-text model is set, so speech is not transcribed. "}
          See <Link to="/settings?tab=access">Settings → Access & AI</Link>.
        </Alert>
      )}
      {run.isPending && <Loading label="Downloading and analyzing. This can take a few minutes" />}
      {run.isError && <Alert tone="danger">{errorMessage(run.error)}</Alert>}
      {r && !run.isPending && (
        <>
          {r.warnings?.map((w) => (
            <Alert key={w} tone="warning">
              {w}
            </Alert>
          ))}
          <div className="grid-2">
            <div className="stack">
              {r.analysis && (
                <Card title="Analysis" actions={<CopyButton text={r.analysis} label="Copy" />}>
                  <div className="pre small break">{r.analysis}</div>
                  <p className="small muted" style={{ marginTop: 8 }}>
                    Written by {st?.vision_model || "the AI model"} from still pictures and the transcript. Check places and speakers yourself. People are not recognized by their face.
                  </p>
                </Card>
              )}
              {transcript && (
                <Card title="Transcript" actions={<CopyButton text={transcript} label="Copy" />}>
                  <div className="pre small break" style={{ maxHeight: 480, overflow: "auto" }}>
                    {transcript}
                  </div>
                </Card>
              )}
            </div>
            <div className="stack">
              <Card title="Video">
                <KV
                  rows={[
                    ["Title", r.video.title],
                    ["Uploader", r.video.uploader_url ? <ExtLink key="u" href={r.video.uploader_url}>{r.video.uploader || r.video.uploader_url}</ExtLink> : r.video.uploader],
                    ["Uploaded", day(r.video.upload_date)],
                    ["Location given", r.video.location],
                    ["Length", clock(r.duration_seconds)],
                    ["Sound", r.has_audio ? "yes" : "no"],
                    ["Description", r.video.description],
                  ]}
                />
              </Card>
              {!!r.frames?.length && (
                <Card title="Frames">
                  <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(130px, 1fr))", gap: 8 }}>
                    {r.frames.map((f) => (
                      <figure key={f.seconds} style={{ margin: 0 }}>
                        <img src={f.image} alt={`Frame at ${clock(f.seconds)}`} style={{ width: "100%", borderRadius: 4, display: "block" }} />
                        <figcaption className="small faint">{clock(f.seconds)}</figcaption>
                      </figure>
                    ))}
                  </div>
                </Card>
              )}
            </div>
          </div>
        </>
      )}
    </ToolPage>
  );
}
