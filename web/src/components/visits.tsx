import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ExternalLink, EyeOff, RotateCcw } from "lucide-react";
import { Link } from "react-router-dom";
import { api, enc, errorMessage } from "../lib/api";
import { relativeTime } from "../lib/format";
import type { Visit } from "../lib/types";
import { Badge, Button, Card, useToast } from "./ui";

export function useVisits(personId: string) {
  return useQuery({ queryKey: ["visits", personId], queryFn: () => api.get<Visit[]>(`/visits?person_id=${enc(personId)}`) });
}

/** Pages an AI client asked the investigator to open in their own browser. */
export function VisitRequests({ personId }: { personId: string }) {
  const q = useVisits(personId);
  const qc = useQueryClient();
  const toast = useToast();
  const set = useMutation({
    mutationFn: ({ id, status }: { id: string; status: "pending" | "dismissed" }) => api.put<Visit>(`/visits/${enc(id)}`, { status }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["visits", personId] }),
    onError: (e) => toast(errorMessage(e), true),
  });
  const visits = q.data ?? [];
  if (visits.length === 0) return null;
  const pending = visits.filter((v) => v.status === "pending").length;
  return (
    <Card title={<>Pages to visit {pending > 0 && <Badge tone="warning">{pending} open</Badge>}</>}>
      <div className="stack">
        <p className="muted small">
          An AI client asked you to open these pages in your own logged-in browser. Capture each one with the seekr browser extension (
          <Link to="/settings?tab=access">Settings → Access & AI</Link>): the capture is added below and the AI can read it.
        </p>
        <div className="list">
          {visits.map((v) => (
            <div key={v.id} className="list-item" style={{ alignItems: "flex-start", opacity: v.status === "dismissed" ? 0.6 : 1 }}>
              <div className="grow" style={{ minWidth: 0 }}>
                <div className="row wrap" style={{ gap: 6 }}>
                  <a href={v.url} target="_blank" rel="noreferrer noopener" style={{ overflowWrap: "anywhere" }}>
                    {v.url}
                  </a>
                  {v.status === "done" && <Badge tone="success">captured</Badge>}
                  {v.status === "dismissed" && <Badge>dismissed</Badge>}
                </div>
                {v.reason && <div className="small">{v.reason}</div>}
                <div className="small muted">
                  {v.requested_by} · {relativeTime(v.created_at)}
                  {v.done_at && <> · {v.status === "done" ? "captured" : "dismissed"} {relativeTime(v.done_at)}</>}
                </div>
              </div>
              <div className="row" style={{ gap: 4 }}>
                {v.status === "pending" && (
                  <>
                    <a className="btn sm" href={v.url} target="_blank" rel="noreferrer noopener">
                      <ExternalLink /> Open
                    </a>
                    <Button size="sm" variant="ghost" iconOnly icon={<EyeOff />} title="Dismiss: you will not visit it" onClick={() => set.mutate({ id: v.id, status: "dismissed" })} />
                  </>
                )}
                {v.status === "dismissed" && (
                  <Button size="sm" variant="ghost" iconOnly icon={<RotateCcw />} title="Ask again" onClick={() => set.mutate({ id: v.id, status: "pending" })} />
                )}
              </div>
            </div>
          ))}
        </div>
      </div>
    </Card>
  );
}
