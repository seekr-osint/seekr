import { useMemo, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Bell, Camera, Check, Clapperboard, History, ImagePlus, Plus, RefreshCw, ScanSearch, Trash, Users, X } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { api, enc, errorMessage, snapshotAvatarUrl } from "../../lib/api";
import { SourcePicker } from "../../components/sources";
import type { Account, AccountSnapshot, AccountStatus, PersonDetail, ScanResult, SavedImage } from "../../lib/types";
import { fieldLabel, formatDateTime, formatField, relativeTime } from "../../lib/format";
import { Alert, Avatar, Badge, Button, Dialog, Empty, ExtLink, Field, Loading, Segmented, useConfirm, useToast } from "../../components/ui";
import { useRefreshPerson } from "./PersonPage";
import { MonitorDialog } from "../Alerts";
import { ChannelVideosDialog, isYouTube } from "./ChannelVideos";
import { CaptureDialog } from "../../components/evidence";

type Filter = "active" | AccountStatus | "all";

export function useServices() {
  return useQuery({
    queryKey: ["services"],
    queryFn: () => api.get<{ services: { name: string; category: string; url: string; custom: boolean; source?: string; nsfw?: boolean }[]; custom_file: string; custom_error: string }>("/services"),
    staleTime: 300_000,
  });
}

export function AccountsTab({ person }: { person: PersonDetail }) {
  const usernames = person.items.filter((i) => i.kind === "username").map((i) => i.value);
  const [username, setUsername] = useState(usernames[0] ?? "");
  const [filter, setFilter] = useState<Filter>("active");
  const [adding, setAdding] = useState(false);
  const [lastScan, setLastScan] = useState<{ username: string; results: ScanResult[] } | null>(null);
  const [sources, setSources] = useState<string[]>([]);
  const refresh = useRefreshPerson(person.id);
  const toast = useToast();

  const scan = useMutation({
    mutationFn: (u: string) => api.post<{ results: ScanResult[]; accounts: Account[] }>(`/people/${enc(person.id)}/scan`, { username: u, sources }),
    onSuccess: (r, u) => {
      refresh();
      setLastScan({ username: u, results: r.results });
      const found = r.results.filter((x) => x.status === "found").length;
      toast(`${found} account${found === 1 ? "" : "s"} found for ${u}`);
      setFilter("found");
    },
    onError: (e) => toast(errorMessage(e), true),
  });

  const counts = useMemo(() => {
    const c: Record<string, number> = { found: 0, confirmed: 0, rejected: 0 };
    person.accounts.forEach((a) => c[a.status]++);
    return c;
  }, [person.accounts]);
  const shown = person.accounts.filter((a) => (filter === "all" ? true : filter === "active" ? a.status !== "rejected" : a.status === filter));
  const failed = lastScan?.results.filter((r) => r.status === "error") ?? [];

  return (
    <div className="stack">
      <div className="card card-body">
        <form
          className="row wrap"
          onSubmit={(e) => {
            e.preventDefault();
            if (username.trim()) scan.mutate(username.trim());
          }}
        >
          <input className="input" style={{ flex: "1 1 220px", maxWidth: 320 }} list="person-usernames" placeholder="Username to scan" value={username} onChange={(e) => setUsername(e.target.value)} />
          <datalist id="person-usernames">
            {usernames.map((u) => (
              <option key={u} value={u} />
            ))}
          </datalist>
          <Button type="submit" variant="primary" icon={<ScanSearch />} loading={scan.isPending} disabled={!username.trim()}>
            {scan.isPending ? "Scanning…" : "Scan"}
          </Button>
          <Button type="button" icon={<Plus />} onClick={() => setAdding(true)}>
            Add manually
          </Button>
          <span className="muted small">Found accounts are added for review; confirm the ones that really belong to {person.name}.</span>
        </form>
        <div style={{ marginTop: 8 }}>
          <SourcePicker value={sources} onChange={setSources} />
        </div>
        {failed.length > 0 && (
          <div style={{ marginTop: 12 }}>
            <Alert tone="warning">
              <div className="stack-sm" style={{ gap: 4 }}>
                <span>
                  {failed.length} service{failed.length === 1 ? "" : "s"} could not be checked, so they say nothing about whether an account exists:
                </span>
                <ul className="small" style={{ margin: 0, paddingLeft: 18 }}>
                  {failed.map((f) => (
                    <li key={f.service}>
                      <strong>{f.service}</strong>: {f.error || "unknown error"}
                    </li>
                  ))}
                </ul>
                <span className="small muted">
                  "Blocked" and "rate limited" usually mean the site refuses automated requests from your IP address (common for Reddit and sites behind Cloudflare).
                  Try again later, or set a proxy under Settings or on the case. Settings → Services shows which services fail repeatedly.
                </span>
              </div>
            </Alert>
          </div>
        )}
      </div>

      <div className="row wrap">
        <Segmented<Filter>
          value={filter}
          onChange={setFilter}
          options={[
            { id: "active", label: `Active (${counts.found + counts.confirmed})` },
            { id: "found", label: `To review (${counts.found})` },
            { id: "confirmed", label: `Confirmed (${counts.confirmed})` },
            { id: "rejected", label: `Rejected (${counts.rejected})` },
          ]}
        />
      </div>

      {shown.length === 0 ? (
        <div className="card">
          <Empty title={person.accounts.length ? "Nothing in this view" : "No accounts yet"}>
            {person.accounts.length ? "Pick another filter." : "Scan a username to check it on all supported services."}
          </Empty>
        </div>
      ) : (
        <div className="account-grid">
          {shown.map((a) => (
            <AccountCard key={a.id} account={a} personId={person.id} />
          ))}
        </div>
      )}
      {adding && <AddAccountDialog personId={person.id} onClose={() => setAdding(false)} />}
    </div>
  );
}

function AccountCard({ account: a, personId }: { account: Account; personId: string }) {
  const refresh = useRefreshPerson(personId);
  const toast = useToast();
  const confirm = useConfirm();
  const [history, setHistory] = useState(false);
  const [videos, setVideos] = useState(false);
  const [watching, setWatching] = useState(false);
  const [capturing, setCapturing] = useState(false);
  const onErr = (e: unknown) => toast(errorMessage(e), true);
  const setStatus = useMutation({
    mutationFn: (status: AccountStatus) => api.put(`/accounts/${enc(a.id)}`, { ...a, status }),
    onSuccess: refresh,
    onError: onErr,
  });
  const recheck = useMutation({
    mutationFn: () => api.post<{ status: ScanResult["status"]; error?: string; account: Account }>(`/accounts/${enc(a.id)}/refresh`),
    onSuccess: (r) => {
      refresh();
      if (r.status === "found") toast("Checked; changes are kept in the history");
      else toast(r.status === "error" ? `Check failed: ${r.error}` : "The account no longer exists", r.status === "error");
    },
    onError: onErr,
  });
  const saveAvatar = useMutation({
    mutationFn: () => api.post<SavedImage>(`/accounts/${enc(a.id)}/save-avatar`),
    onSuccess: (r) => {
      refresh();
      toast(r.duplicate ? (r.replaced ? "Same picture already saved; kept this larger copy" : "Same picture already saved; added this account to where it was found") : "Picture saved to media");
    },
    onError: onErr,
  });
  const del = useMutation({ mutationFn: () => api.del(`/accounts/${enc(a.id)}`), onSuccess: refresh, onError: onErr });
  const fields = Object.entries(a.data ?? {}).filter(([, v]) => v !== "" && v !== null && typeof v !== "object");
  const navigate = useNavigate();
  const social = socialTarget(a);

  return (
    <div className={`account-card ${a.status}`}>
      <div className="head">
        <Avatar name={a.service} url={a.avatar_url || undefined} />
        <div className="grow">
          <div className="row" style={{ gap: 6 }}>
            <strong className="truncate">{a.service}</strong>
            {a.status === "found" && <Badge tone="warning">review</Badge>}
            {a.status === "confirmed" && <Badge tone="success">confirmed</Badge>}
            {a.status === "rejected" && <Badge>rejected</Badge>}
            <span className="spacer" />
            <span className="faint small nowrap" title={`Last checked ${formatDateTime(a.checked_at)}`}>
              {relativeTime(a.checked_at)}
            </span>
          </div>
          <div className="small truncate">
            <ExtLink href={a.url}>{a.display_name ? `${a.display_name} (${a.username})` : a.username}</ExtLink>
          </div>
        </div>
      </div>
      {a.bio && <div className="bio">{a.bio}</div>}
      {fields.length > 0 && (
        <div className="meta">
          {fields.map(([k, v]) => (
            <Badge key={k}>
              {fieldLabel(k)}: {formatField(k, v)}
            </Badge>
          ))}
        </div>
      )}
      <div className="foot">
        {a.status !== "confirmed" && (
          <Button size="sm" icon={<Check />} onClick={() => setStatus.mutate("confirmed")}>
            Confirm
          </Button>
        )}
        {a.status !== "rejected" && (
          <Button size="sm" variant="ghost" icon={<X />} onClick={() => setStatus.mutate("rejected")}>
            Reject
          </Button>
        )}
        <span className="spacer" />
        <Button size="sm" variant="ghost" iconOnly icon={<RefreshCw />} title="Check again" loading={recheck.isPending} onClick={() => recheck.mutate()} />
        {social && (
          <Button
            size="sm"
            variant="ghost"
            iconOnly
            icon={<Users />}
            title="Followers and mutual connections"
            onClick={() => navigate(`/tools/social?network=${social.network}&handle=${enc(social.handle)}&person=${enc(personId)}`)}
          />
        )}
        <Button size="sm" variant="ghost" iconOnly icon={<History />} title="Profile history" onClick={() => setHistory(true)} />
        {isYouTube(a) && <Button size="sm" variant="ghost" iconOnly icon={<Clapperboard />} title="Download videos" onClick={() => setVideos(true)} />}
        <Button size="sm" variant="ghost" iconOnly icon={<Bell />} title="Watch for profile changes" onClick={() => setWatching(true)} />
        {a.url && <Button size="sm" variant="ghost" iconOnly icon={<Camera />} title="Capture profile page as evidence" onClick={() => setCapturing(true)} />}
        {watching && (
          <MonitorDialog initial={{ kind: "account", target: a.id, label: `${a.service} ${a.username}`, person_id: personId }} onClose={() => setWatching(false)} />
        )}
        {capturing && <CaptureDialog personId={personId} initialUrl={a.url} onClose={() => setCapturing(false)} />}
        {a.avatar_url && <Button size="sm" variant="ghost" iconOnly icon={<ImagePlus />} title="Save picture to media" loading={saveAvatar.isPending} onClick={() => saveAvatar.mutate()} />}
        <Button
          size="sm"
          variant="ghost"
          iconOnly
          icon={<Trash />}
          title="Delete"
          onClick={async () => {
            if (await confirm({ title: `Delete ${a.service} account ${a.username}?`, body: <p className="muted">Its history is deleted too. To hide a false positive, reject it instead: rejected accounts are not suggested again.</p>, confirm: "Delete", danger: true }))
              del.mutate();
          }}
        />
      </div>
      {videos && <ChannelVideosDialog account={a} onClose={() => setVideos(false)} />}
      {history && <HistoryDialog account={a} onClose={() => setHistory(false)} />}
    </div>
  );
}

function HistoryDialog({ account, onClose }: { account: Account; onClose: () => void }) {
  const q = useQuery({ queryKey: ["account-history", account.id], queryFn: () => api.get<AccountSnapshot[]>(`/accounts/${enc(account.id)}/history`) });
  // Pictures that differ, newest first.
  const pictures = (q.data ?? []).filter((s, i, all) => s.avatar_id && all.findIndex((x) => x.avatar_id === s.avatar_id) === i);
  return (
    <Dialog title={`${account.service} · ${account.username}: history`} onClose={onClose} wide>
      {q.isLoading ? (
        <Loading />
      ) : q.isError ? (
        <Alert tone="danger">{errorMessage(q.error)}</Alert>
      ) : q.data!.length === 0 ? (
        <p className="muted">No snapshots yet.</p>
      ) : (
        <div className="stack">
          <p className="muted small">A snapshot is stored every time a check finds a changed profile, with a copy of the profile picture.</p>
          {pictures.length > 0 && (
            <div>
              <h3 style={{ margin: "0 0 8px" }}>Profile pictures ({pictures.length})</h3>
              <div className="row wrap" style={{ gap: 12 }}>
                {pictures.map((s) => (
                  <a key={s.avatar_id} href={snapshotAvatarUrl(account.id, s.avatar_id!)} target="_blank" rel="noopener noreferrer" className="small muted" style={{ width: 110 }}>
                    <img
                      src={snapshotAvatarUrl(account.id, s.avatar_id!)}
                      alt={`Profile picture saved ${formatDateTime(s.avatar_saved_at)}`}
                      loading="lazy"
                      style={{ width: 110, height: 110, objectFit: "cover", borderRadius: 8, display: "block", marginBottom: 4 }}
                    />
                    since {formatDateTime(s.avatar_saved_at)}
                  </a>
                ))}
              </div>
            </div>
          )}
          {q.data!.map((s) => (
            <div key={s.id} className="card card-body stack-sm">
              <div className="row">
                <Avatar name={account.service} url={s.avatar_id ? snapshotAvatarUrl(account.id, s.avatar_id) : s.avatar_url || undefined} size="sm" />
                <strong>{s.display_name || account.username}</strong>
                <span className="spacer" />
                <span className="faint small">{formatDateTime(s.taken_at)}</span>
              </div>
              {s.bio && <div className="small" style={{ whiteSpace: "pre-wrap" }}>{s.bio}</div>}
              <div className="row wrap" style={{ gap: 4 }}>
                {Object.entries(s.data ?? {})
                  .filter(([, v]) => typeof v !== "object")
                  .map(([k, v]) => (
                    <Badge key={k}>
                      {fieldLabel(k)}: {formatField(k, v)}
                    </Badge>
                  ))}
              </div>
            </div>
          ))}
        </div>
      )}
    </Dialog>
  );
}

function AddAccountDialog({ personId, onClose }: { personId: string; onClose: () => void }) {
  const services = useServices();
  const [service, setService] = useState("");
  const [username, setUsername] = useState("");
  const [url, setUrl] = useState("");
  const refresh = useRefreshPerson(personId);
  const toast = useToast();
  const add = useMutation({
    mutationFn: () => api.post(`/people/${enc(personId)}/accounts`, { service, username, url, status: "confirmed" }),
    onSuccess: () => {
      refresh();
      onClose();
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  const valid = service.trim() && username.trim();
  return (
    <Dialog
      title="Add account"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!valid} loading={add.isPending} onClick={() => add.mutate()}>
            Add
          </Button>
        </>
      }
    >
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault();
          if (valid) add.mutate();
        }}
      >
        <Field label="Service" hint="Pick a known service or type any name.">
          <input className="input" list="all-services" value={service} onChange={(e) => setService(e.target.value)} autoFocus />
          <datalist id="all-services">
            {services.data?.services.map((s) => (
              <option key={s.name} value={s.name} />
            ))}
          </datalist>
        </Field>
        <Field label="Username">
          <input className="input" value={username} onChange={(e) => setUsername(e.target.value)} />
        </Field>
        <Field label="Profile URL" hint="Filled in automatically for known services.">
          <input className="input" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://…" />
        </Field>
        <button type="submit" hidden />
      </form>
    </Dialog>
  );
}

/** The social-connections tool's network and handle for an account, if supported. */
function socialTarget(a: Account): { network: string; handle: string } | null {
  const svc = a.service.toLowerCase();
  if (svc === "github") return { network: "github", handle: a.username };
  if (svc === "bluesky") return { network: "bluesky", handle: a.username };
  if (svc.startsWith("mastodon") && a.url) return { network: "mastodon", handle: a.url };
  return null;
}
