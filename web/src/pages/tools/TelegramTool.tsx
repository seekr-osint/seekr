import { useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { api, enc, errorMessage } from "../../lib/api";
import { formatDateTime } from "../../lib/format";
import { Alert, Avatar, Badge, Button, Empty, ExtLink, Loading } from "../../components/ui";
import { ToolForm, ToolPage } from "../../components/tool";

interface Channel {
  username: string;
  title: string;
  description: string;
  avatar_url: string;
  counters: Record<string, string>;
  messages: { id: number; url: string; author?: string; text: string; date: string; views?: string; photos: string[]; forwarded?: string }[];
  before: number;
}

export default function TelegramTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const [filter, setFilter] = useState("");
  const q = useInfiniteQuery({
    queryKey: ["tool", "telegram", input],
    queryFn: ({ pageParam }) => api.get<Channel>(`/tools/telegram/${enc(input)}${pageParam ? `?before=${pageParam}` : ""}`),
    initialPageParam: 0,
    getNextPageParam: (last) => (last.before > 1 && last.messages.length ? last.before : undefined),
    enabled: !!input,
    retry: false,
    staleTime: Infinity,
  });
  const ch = q.data?.pages[0];
  const msgs = (q.data?.pages ?? []).flatMap((p) => p.messages).sort((a, b) => b.id - a.id);
  const shown = filter ? msgs.filter((m) => m.text.toLowerCase().includes(filter.toLowerCase())) : msgs;

  return (
    <ToolPage title="Telegram channels" description="Reads the public web preview of a Telegram channel: description, counters and message history. No account needed.">
      <ToolForm value={value} onChange={setValue} onSubmit={(v) => setInput(v.replace(/^(https?:\/\/)?t\.me\/(s\/)?/, "").replace(/^@/, "").split("/")[0])} placeholder="channel name or t.me link" button="Open" loading={q.isFetching && !q.isFetchingNextPage} />
      {q.isLoading ? (
        <Loading />
      ) : q.isError ? (
        <Alert tone="danger">{errorMessage(q.error)}</Alert>
      ) : ch ? (
        <div className="stack">
          <div className="card card-body row" style={{ alignItems: "flex-start", gap: 14 }}>
            <Avatar name={ch.title || ch.username} url={ch.avatar_url} size="lg" />
            <div className="stack-sm grow" style={{ flex: 1 }}>
              <div className="row wrap">
                <h2>{ch.title}</h2>
                <ExtLink href={`https://t.me/${ch.username}`}>@{ch.username}</ExtLink>
              </div>
              {ch.description && <p style={{ whiteSpace: "pre-wrap" }}>{ch.description}</p>}
              <div className="row wrap" style={{ gap: 4 }}>
                {Object.entries(ch.counters ?? {}).map(([k, v]) => (
                  <Badge key={k}>
                    {v} {k}
                  </Badge>
                ))}
              </div>
            </div>
          </div>
          {msgs.length > 0 && (
            <div className="row">
              <input className="input" style={{ maxWidth: 320 }} placeholder="Filter loaded messages" value={filter} onChange={(e) => setFilter(e.target.value)} />
              <span className="muted small">{shown.length} of {msgs.length} loaded messages</span>
            </div>
          )}
          {msgs.length === 0 ? (
            <div className="card">
              <Empty title="No public messages">The channel may be private, or it is a group or user, which have no web preview.</Empty>
            </div>
          ) : (
            <div className="card">
              {shown.map((m) => (
                <div key={m.id} className="list-item" style={{ alignItems: "flex-start" }}>
                  <div className="grow stack-sm" style={{ gap: 4 }}>
                    <div className="row small muted wrap">
                      <ExtLink href={m.url}>{formatDateTime(m.date)}</ExtLink>
                      {m.author && <span>· {m.author}</span>}
                      {m.forwarded && <span>· forwarded from {m.forwarded}</span>}
                      {m.views && <span>· {m.views} views</span>}
                    </div>
                    {m.text && <div style={{ whiteSpace: "pre-wrap" }} className="break">{m.text}</div>}
                    {m.photos.length > 0 && (
                      <div className="row wrap">
                        {m.photos.map((p) => (
                          <a key={p} href={p} target="_blank" rel="noreferrer">
                            <img src={p} alt="" referrerPolicy="no-referrer" style={{ height: 90, borderRadius: 4 }} loading="lazy" />
                          </a>
                        ))}
                      </div>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
          {q.hasNextPage && (
            <div>
              <Button loading={q.isFetchingNextPage} onClick={() => q.fetchNextPage()}>
                Load older messages
              </Button>
            </div>
          )}
        </div>
      ) : null}
    </ToolPage>
  );
}
