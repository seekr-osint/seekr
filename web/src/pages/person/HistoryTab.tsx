import { useQuery } from "@tanstack/react-query";
import { api, enc, errorMessage } from "../../lib/api";
import { formatDateTime } from "../../lib/format";
import { Card, Empty, Loading } from "../../components/ui";

type TimelineEvent = { at: string; kind: string; title: string; detail?: string; ref_id?: string };

/** Dated history of a person: when each fact, account, file and note was recorded. */
export function HistoryTab({ personId }: { personId: string }) {
  const q = useQuery({
    queryKey: ["person-timeline", personId],
    queryFn: () => api.get<TimelineEvent[]>(`/people/${enc(personId)}/timeline`),
  });
  return (
    <Card title="History">
      {q.isLoading && <Loading />}
      {q.isError && <div className="muted">{errorMessage(q.error)}</div>}
      {q.data && q.data.length === 0 && <Empty title="Nothing recorded yet" />}
      {q.data && q.data.length > 0 && (
        <ol style={{ listStyle: "none", margin: 0, padding: 0 }}>
          {q.data.map((e, i) => (
            <li key={`${e.kind}-${e.ref_id ?? i}-${i}`} style={{ display: "grid", gridTemplateColumns: "170px 1fr", gap: 12, padding: "8px 0", borderTop: i ? "1px solid var(--border, #e5e5e5)" : "none" }}>
              <span className="muted small">{formatDateTime(e.at)}</span>
              <span>
                {e.title}
                {e.detail && <span className="muted"> · {e.detail}</span>}
              </span>
            </li>
          ))}
        </ol>
      )}
    </Card>
  );
}
