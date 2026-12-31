import { useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { api, enc, errorMessage } from "../../lib/api";
import type { SocialAccount, SocialResult } from "../../lib/types";
import { Alert, Avatar, Badge, Button, Card, Empty, ExtLink, Loading, Segmented } from "../../components/ui";
import { ToolPage } from "../../components/tool";

const NETWORKS = [
  { id: "mastodon", label: "Mastodon", placeholder: "jane@mastodon.social" },
  { id: "bluesky", label: "Bluesky", placeholder: "jane.bsky.social" },
  { id: "github", label: "GitHub", placeholder: "octocat" },
] as const;
type Network = (typeof NETWORKS)[number]["id"];
type ListKind = "mutuals" | "followers" | "following";

export default function SocialTool() {
  const [params, setParams] = useSearchParams();
  const network = (NETWORKS.find((n) => n.id === params.get("network"))?.id ?? "mastodon") as Network;
  const handle = params.get("handle") ?? "";
  const person = params.get("person") ?? "";
  const [value, setValue] = useState(handle);
  const [net, setNet] = useState<Network>(network);
  const [list, setList] = useState<ListKind>("mutuals");
  const [filter, setFilter] = useState("");
  const q = useQuery({
    queryKey: ["tool", "social", network, handle, person],
    queryFn: () => api.get<SocialResult>(`/tools/social/${network}?handle=${enc(handle)}&person_id=${enc(person)}`),
    enabled: !!handle,
    retry: false,
    staleTime: Infinity,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (value.trim()) setParams({ network: net, handle: value.trim(), ...(person ? { person } : {}) });
  };
  const g = q.data?.graph;
  const accounts: SocialAccount[] = g ? g[list] : [];
  const shown = accounts.filter((a) => !filter || (a.handle + " " + (a.name ?? "")).toLowerCase().includes(filter.toLowerCase()));
  return (
    <ToolPage
      title="Social connections"
      description="Followers, following and mutual connections of a public Mastodon, Bluesky or GitHub account, and which of them already belong to people in seekr. Mutuals are often friends, colleagues or the person's other accounts."
    >
      <form className="row wrap" onSubmit={submit}>
        <Segmented options={NETWORKS.map((n) => ({ id: n.id, label: n.label }))} value={net} onChange={setNet} />
        <input
          className="input"
          style={{ flex: "1 1 240px", maxWidth: 360 }}
          value={value}
          onChange={(e) => setValue(e.target.value)}
          placeholder={NETWORKS.find((n) => n.id === net)!.placeholder}
          spellCheck={false}
          autoCapitalize="off"
        />
        <Button type="submit" variant="primary" loading={q.isFetching} disabled={!value.trim()}>
          Load
        </Button>
      </form>
      {q.isLoading && <Loading label="Loading connections" />}
      {q.isError && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
      {g && (
        <>
          <Card>
            <div className="row">
              <Avatar name={g.account.name || g.account.handle} url={g.account.avatar} size="lg" />
              <div className="grow">
                <h2 style={{ margin: 0 }}>{g.account.name || g.account.handle}</h2>
                <ExtLink href={g.account.url}>{g.account.handle}</ExtLink>
                <div className="small muted">
                  {g.followers_count} followers · {g.following_count} following · {g.mutuals.length} mutual
                </div>
              </div>
            </div>
            {g.truncated && (
              <Alert tone="warning">The lists are long; seekr loaded the first pages only, so some connections are missing.</Alert>
            )}
          </Card>
          {q.data!.known.length > 0 && (
            <Card title={`Known people (${q.data!.known.length})`}>
              <div className="stack-sm">
                {q.data!.known.map((k) => (
                  <div key={k.account_id + k.relation} className="row">
                    <Badge tone={k.relation === "mutual" ? "accent" : undefined}>{k.relation}</Badge>
                    <span className="mono">{k.handle}</span>
                    <span className="muted">is</span>
                    <Link to={`/people/${k.person_id}`}>{k.person_name}</Link>
                  </div>
                ))}
              </div>
            </Card>
          )}
          <Card
            title={
              <Segmented
                options={[
                  { id: "mutuals", label: `Mutual (${g.mutuals.length})` },
                  { id: "followers", label: `Followers (${g.followers.length})` },
                  { id: "following", label: `Following (${g.following.length})` },
                ]}
                value={list}
                onChange={setList}
              />
            }
            actions={<input className="input" style={{ width: 200 }} placeholder="Filter" value={filter} onChange={(e) => setFilter(e.target.value)} />}
            bodyless
          >
            {shown.length === 0 ? (
              <Empty title="No accounts" />
            ) : (
              <div className="list">
                {shown.map((a) => (
                  <div key={a.handle} className="list-item">
                    <Avatar name={a.name || a.handle} url={a.avatar} size="sm" />
                    <div className="grow">
                      <div>{a.name || a.handle}</div>
                      <div className="small faint mono">{a.handle}</div>
                    </div>
                    <ExtLink href={a.url}>Open</ExtLink>
                    <Link className="btn sm ghost" to={`/tools/social?network=${g.network}&handle=${enc(a.handle)}`}>
                      Connections
                    </Link>
                  </div>
                ))}
              </div>
            )}
          </Card>
        </>
      )}
    </ToolPage>
  );
}
