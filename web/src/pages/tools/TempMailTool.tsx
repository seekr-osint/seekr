import { useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Inbox, RefreshCw, Trash } from "lucide-react";
import { api, enc, errorMessage } from "../../lib/api";
import type { Mail, Mailbox, MailSummary } from "../../lib/types";
import { formatDateTime } from "../../lib/format";
import { Alert, Button, CopyButton, Dialog, Empty, Loading, useLocalStorage, useToast } from "../../components/ui";
import { ToolPage } from "../../components/tool";

export default function TempMailTool() {
  const [box, setBox] = useLocalStorage<Mailbox | null>("seekr.tempmail", null);
  const [open, setOpen] = useState<string | null>(null);
  const toast = useToast();
  const create = useMutation({
    mutationFn: () => api.post<Mailbox>("/tools/tempmail"),
    onSuccess: setBox,
    onError: (e) => toast(errorMessage(e), true),
  });
  const headers = box ? { "X-Mail-Token": box.token } : undefined;
  const msgs = useQuery({
    queryKey: ["tool", "tempmail", box?.address],
    queryFn: () => api.get<MailSummary[]>("/tools/tempmail/messages", headers),
    enabled: !!box,
    refetchInterval: 10_000,
    retry: false,
  });

  return (
    <ToolPage title="Temporary mail" description="A disposable inbox from mail.tm for sign-ups and verification mails. The inbox is public to whoever knows its password, so don't use it for anything sensitive.">
      {!box ? (
        <div className="card">
          <Empty icon={<Inbox />} title="No inbox yet">
            <Button variant="primary" loading={create.isPending} onClick={() => create.mutate()} style={{ marginTop: 12 }}>
              Create inbox
            </Button>
          </Empty>
        </div>
      ) : (
        <>
          <div className="card card-body row wrap">
            <code style={{ fontSize: "var(--fs-lg)" }}>{box.address}</code>
            <CopyButton text={box.address} />
            <span className="spacer" />
            <span className="muted small">Password: <code>{box.password}</code></span>
            <Button size="sm" icon={<RefreshCw />} loading={msgs.isFetching} onClick={() => msgs.refetch()}>
              Refresh
            </Button>
            <Button size="sm" variant="ghost" icon={<Trash />} onClick={() => setBox(null)}>
              Discard
            </Button>
          </div>
          {msgs.isLoading ? (
            <Loading />
          ) : msgs.isError ? (
            <Alert tone="danger">{errorMessage(msgs.error)}</Alert>
          ) : msgs.data!.length === 0 ? (
            <div className="card">
              <Empty title="No mail yet">Checked every 10 seconds.</Empty>
            </div>
          ) : (
            <div className="card">
              {msgs.data!.map((m) => (
                <div key={m.id} className="list-item clickable" style={{ cursor: "pointer" }} onClick={() => setOpen(m.id)}>
                  <div className="grow">
                    <div className="row">
                      <strong className={m.seen ? "" : ""}>{m.subject || "(no subject)"}</strong>
                      <span className="spacer" />
                      <span className="faint small nowrap">{formatDateTime(m.created_at)}</span>
                    </div>
                    <div className="small muted truncate">
                      {m.from_name ? `${m.from_name} <${m.from}>` : m.from} · {m.intro}
                    </div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </>
      )}
      {open && box && <MailDialog id={open} token={box.token} onClose={() => setOpen(null)} />}
    </ToolPage>
  );
}

function MailDialog({ id, token, onClose }: { id: string; token: string; onClose: () => void }) {
  const q = useQuery({ queryKey: ["tool", "tempmail-msg", id], queryFn: () => api.get<Mail>(`/tools/tempmail/messages/${enc(id)}`, { "X-Mail-Token": token }) });
  const [html, setHtml] = useState(false);
  return (
    <Dialog title={q.data?.subject || "Message"} onClose={onClose} wide>
      {q.isLoading ? (
        <Loading />
      ) : q.isError ? (
        <Alert tone="danger">{errorMessage(q.error)}</Alert>
      ) : (
        <div className="stack-sm">
          <div className="small muted">
            From {q.data!.from_name} &lt;{q.data!.from}&gt; · {formatDateTime(q.data!.created_at)}
          </div>
          {q.data!.html.length > 0 && (
            <div>
              <Button size="sm" variant="ghost" onClick={() => setHtml(!html)}>
                {html ? "Show text" : "Show HTML"}
              </Button>
            </div>
          )}
          {html ? (
            // Sandboxed without scripts, so the mail cannot run code or reach the app.
            <iframe title="mail" sandbox="" srcDoc={q.data!.html.join("")} style={{ width: "100%", height: 480, border: "1px solid var(--border)", borderRadius: 6, background: "#fff" }} />
          ) : (
            <div className="code-block" style={{ maxHeight: 480, whiteSpace: "pre-wrap" }}>
              {q.data!.text}
            </div>
          )}
        </div>
      )}
    </Dialog>
  );
}
