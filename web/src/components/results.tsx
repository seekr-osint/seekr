import { useMemo, useState } from "react";
import { CheckCircle2, CircleAlert, CircleSlash, MinusCircle } from "lucide-react";
import type { DomainResult, EmailResult, IPResult, PhoneResult, ScanResult } from "../lib/types";
import { fieldLabel, formatDate, formatField } from "../lib/format";
import { Alert, Avatar, Badge, CopyButton, ExtLink, Segmented } from "./ui";
import { MiniMap } from "./MiniMap";

function Errors({ errors }: { errors?: Record<string, string> }) {
  if (!errors || Object.keys(errors).length === 0) return null;
  return (
    <Alert tone="warning">
      Some checks failed:{" "}
      {Object.entries(errors)
        .map(([k, v]) => `${k} (${v})`)
        .join("; ")}
    </Alert>
  );
}

export function KV({ rows }: { rows: [string, React.ReactNode][] }) {
  const shown = rows.filter(([, v]) => v !== undefined && v !== null && v !== "" && !(Array.isArray(v) && v.length === 0));
  if (shown.length === 0) return null;
  return (
    <dl className="kv">
      {shown.map(([k, v]) => (
        <div key={k} style={{ display: "contents" }}>
          <dt>{k}</dt>
          <dd>{v}</dd>
        </div>
      ))}
    </dl>
  );
}

export function EmailResultView({ r }: { r: EmailResult }) {
  return (
    <div className="stack">
      <Errors errors={r.errors} />
      <div className="grid-2">
        <div className="stack-sm">
          <h3>Address</h3>
          <KV
            rows={[
              ["Domain", r.domain],
              ["Provider", r.provider || "unknown"],
              ["Mail servers", r.mx.length ? r.mx.join(", ") : <span className="faint">none (domain does not receive mail)</span>],
              ["Disposable", r.disposable ? <Badge tone="warning">yes</Badge> : "no"],
            ]}
          />
        </div>
        {r.gravatar && (
          <div className="stack-sm">
            <h3>Gravatar</h3>
            <div className="row" style={{ alignItems: "flex-start", gap: 12 }}>
              <Avatar name={r.gravatar.display_name || r.email} url={r.gravatar.avatar_url} size="lg" square />
              <KV
                rows={[
                  ["Name", r.gravatar.display_name],
                  ["Location", r.gravatar.location],
                  ["About", r.gravatar.description],
                  ["Profile", r.gravatar.profile_url && <ExtLink href={r.gravatar.profile_url} />],
                ]}
              />
            </div>
          </div>
        )}
      </div>
      <div className="stack-sm">
        <h3>Registered on</h3>
        {r.hits.length === 0 ? (
          <p className="muted">No accounts found with the checks seekr can run without API keys.</p>
        ) : (
          <table className="table card">
            <tbody>
              {r.hits.map((h, i) => (
                <tr key={i}>
                  <td style={{ width: 180 }}>
                    <strong>{h.service}</strong>
                  </td>
                  <td>{h.username && <code>{h.username}</code>}</td>
                  <td className="muted small break">{h.detail}</td>
                  <td className="actions">{h.url && <ExtLink href={h.url}>open</ExtLink>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
      <div className="stack-sm">
        <h3>Data breaches</h3>
        {r.breaches.length === 0 ? (
          <p className="muted">Not found in breaches known to XposedOrNot.</p>
        ) : (
          <div className="row wrap">
            {r.breaches.map((b) => (
              <Badge key={b.name} tone="danger">
                {b.name}
              </Badge>
            ))}
          </div>
        )}
      </div>
      <EmailExtras r={r} />
    </div>
  );
}

export function PhoneResultView({ r }: { r: PhoneResult }) {
  if (r.error) return <Alert tone="danger">Could not parse number: {r.error}</Alert>;
  return (
    <div className="stack">
      {!r.valid && <Alert tone="warning">This number is not valid for its country{r.possible ? " (but has a possible length)" : ""}.</Alert>}
      <KV
        rows={[
          ["International", r.international && <code>{r.international}</code>],
          ["National", r.national && <code>{r.national}</code>],
          ["E.164", r.e164 && <code>{r.e164}</code>],
          ["Country", r.region && `${r.region} (+${r.country_code})`],
          ["Location", r.location],
          ["Line type", r.line_type],
          ["Carrier", r.carrier && `${r.carrier} (original carrier, number may be ported)`],
          ["Time zones", r.time_zones?.join(", ")],
        ]}
      />
      {r.links.length > 0 && (
        <div className="stack-sm">
          <h3>Continue in</h3>
          <div className="link-grid">
            {r.links.map((l) => (
              <a key={l.name} className="link-tile" href={l.url} target="_blank" rel="noopener noreferrer nofollow">
                <strong>{l.name}</strong>
                {l.note && <span className="meta">{l.note}</span>}
              </a>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

export function IPResultView({ r }: { r: IPResult }) {
  const g = r.geo;
  return (
    <div className="stack">
      <Errors errors={r.errors} />
      {r.private && <Alert>This is a private or reserved address; it cannot be geolocated.</Alert>}
      <div className="grid-2">
        <div className="stack-sm">
          <KV
            rows={[
              ["Version", r.version && `IPv${r.version}`],
              ["Hostnames", r.hostnames.length ? r.hostnames.join(", ") : undefined],
              ["Location", g && [g.city, g.region, g.country].filter(Boolean).join(", ")],
              ["Coordinates", g && `${g.latitude.toFixed(4)}, ${g.longitude.toFixed(4)}`],
              ["Time zone", g?.time_zone],
              ["ASN", g?.asn ? `AS${g.asn}` : undefined],
              ["Organization", g?.org],
              ["ISP", g?.isp],
              ["Network", r.network && `${r.network.name} (${r.network.handle})`],
              ["Range", r.network?.range],
              ["Registrant", r.network?.orgs.join(", ")],
              ["Abuse contact", r.network?.abuse.join(", ")],
            ]}
          />
          <p className="faint small">IP geolocation is approximate; it usually points to the provider, not the person.</p>
        </div>
        {g && (g.latitude !== 0 || g.longitude !== 0) && <MiniMap lat={g.latitude} lon={g.longitude} label={r.ip} />}
      </div>
      <IPExtras r={r} />
    </div>
  );
}

export function DomainResultView({ r }: { r: DomainResult }) {
  const reg = r.registration;
  return (
    <div className="stack">
      <Errors errors={r.errors} />
      <div className="grid-2">
        <div className="stack-sm">
          <h3>Registration</h3>
          {reg ? (
            <KV
              rows={[
                ["Registrar", reg.registrar],
                ["Registrant", reg.registrant],
                ["Created", formatDate(reg.created)],
                ["Updated", formatDate(reg.updated)],
                ["Expires", formatDate(reg.expires)],
                ["Status", reg.status.join(", ")],
                ["Name servers", reg.nameservers.join(", ")],
              ]}
            />
          ) : (
            <p className="muted">No RDAP record available.</p>
          )}
        </div>
        <div className="stack-sm">
          <h3>DNS</h3>
          <KV
            rows={[
              ["A", r.dns.a.join(", ")],
              ["AAAA", r.dns.aaaa.join(", ")],
              ["CNAME", r.dns.cname],
              ["MX", r.dns.mx.join(", ")],
              ["NS", r.dns.ns.join(", ")],
              [
                "TXT",
                r.dns.txt.length ? (
                  <div className="stack-sm">
                    {r.dns.txt.map((t, i) => (
                      <code key={i} className="break">
                        {t}
                      </code>
                    ))}
                  </div>
                ) : undefined,
              ],
            ]}
          />
        </div>
      </div>
      {r.subdomains.length > 0 && (
        <div className="stack-sm">
          <div className="row">
            <h3>Subdomains</h3>
            <span className="muted small">{r.subdomains.length} from certificate transparency logs</span>
            <span className="spacer" />
            <CopyButton text={r.subdomains.join("\n")} label="Copy all" />
          </div>
          <div className="code-block" style={{ maxHeight: 280 }}>
            {r.subdomains.join("\n")}
          </div>
        </div>
      )}
    </div>
  );
}

const statusIcon = {
  found: <CheckCircle2 size={15} color="var(--success)" />,
  not_found: <MinusCircle size={15} color="var(--text-3)" />,
  error: <CircleAlert size={15} color="var(--warning)" />,
  skipped: <CircleSlash size={15} color="var(--text-3)" />,
};

export function ScanResultsView({ results, actions }: { results: ScanResult[]; actions?: (r: ScanResult) => React.ReactNode }) {
  const [filter, setFilter] = useState<"found" | "all">("found");
  const counts = useMemo(() => {
    const c = { found: 0, not_found: 0, error: 0, skipped: 0 };
    results.forEach((r) => c[r.status]++);
    return c;
  }, [results]);
  const shown = filter === "found" ? results.filter((r) => r.status === "found") : results;
  return (
    <div className="stack-sm">
      <div className="row wrap">
        <Segmented
          value={filter}
          onChange={setFilter}
          options={[
            { id: "found", label: `Found (${counts.found})` },
            { id: "all", label: `All (${results.length})` },
          ]}
        />
        <span className="muted small">
          {counts.not_found} not found · {counts.error} failed · {counts.skipped} skipped (username not allowed)
        </span>
      </div>
      {shown.length === 0 ? (
        <p className="muted" style={{ padding: "12px 0" }}>
          No accounts found.
        </p>
      ) : (
        <div className="card table-wrap">
          <table className="table">
            <tbody>
              {shown.map((r) => (
                <tr key={r.service}>
                  <td style={{ width: 24 }}>{statusIcon[r.status]}</td>
                  <td style={{ width: 200 }}>
                    <div className="row">
                      {r.status === "found" && <Avatar name={r.service} url={r.avatar_url} size="sm" />}
                      <div>
                        <strong>{r.service}</strong>
                        <div className="faint small">{r.category}</div>
                      </div>
                    </div>
                  </td>
                  <td>
                    {r.status === "found" ? (
                      <div className="stack-sm" style={{ gap: 2 }}>
                        <ExtLink href={r.url} />
                        {(r.display_name || r.bio) && (
                          <span className="small muted">
                            {r.display_name && <strong>{r.display_name}</strong>}
                            {r.display_name && r.bio && " · "}
                            {r.bio && r.bio.slice(0, 160)}
                          </span>
                        )}
                        {r.fields && (
                          <div className="row wrap" style={{ gap: 4 }}>
                            {Object.entries(r.fields).map(([k, v]) => (
                              <Badge key={k}>
                                {fieldLabel(k)}: {formatField(k, v)}
                              </Badge>
                            ))}
                          </div>
                        )}
                      </div>
                    ) : r.status === "error" ? (
                      <span className="small" style={{ color: "var(--warning)" }}>
                        {r.error}
                      </span>
                    ) : (
                      <span className="faint small">{r.status === "skipped" ? "username format not allowed here" : "not found"}</span>
                    )}
                  </td>
                  {actions && <td className="actions">{actions(r)}</td>}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

/** Renders a stored lookup result for an item of the given kind. */
export function LookupView({ kind, data }: { kind: string; data: unknown }) {
  if (!data || typeof data !== "object") return null;
  switch (kind) {
    case "email":
      return <EmailResultView r={data as EmailResult} />;
    case "phone":
      return <PhoneResultView r={data as PhoneResult} />;
    case "ip":
      return <IPResultView r={data as IPResult} />;
    case "domain":
    case "website":
      return <DomainResultView r={data as DomainResult} />;
  }
  return null;
}

function EmailExtras({ r }: { r: EmailResult }) {
  if (!r.hibp && !r.hunter) return null;
  return (
    <div className="grid-2">
      {r.hibp && (
        <div className="stack-sm">
          <h3>Have I Been Pwned ({r.hibp.length})</h3>
          {r.hibp.length === 0 ? (
            <p className="muted small">Not in any known breach.</p>
          ) : (
            <div className="card list">
              {r.hibp.map((b) => (
                <div key={b.Name} className="list-item" style={{ alignItems: "flex-start" }}>
                  <div className="grow">
                    <strong>{b.Title}</strong> <span className="small muted">{b.BreachDate}</span>
                    <div className="small muted">{b.DataClasses.join(", ")}</div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
      {r.hunter && (
        <div className="stack-sm">
          <h3>Hunter.io</h3>
          <KV
            rows={[
              ["Deliverability", r.hunter.result],
              ["Score", `${r.hunter.score}/100`],
              ["Webmail", r.hunter.webmail ? "yes" : "no"],
              ["Accept-all domain", r.hunter.accept_all ? "yes" : "no"],
            ]}
          />
          {r.hunter.sources?.length > 0 && (
            <div className="stack-sm small">
              <span className="muted">Found on {r.hunter.sources.length} page(s):</span>
              {r.hunter.sources.slice(0, 10).map((x) => (
                <ExtLink key={x.uri} href={x.uri}>
                  {x.uri}
                </ExtLink>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function IPExtras({ r }: { r: IPResult }) {
  if (!r.shodan && !r.censys) return null;
  return (
    <div className="grid-2">
      {r.shodan && (
        <div className="stack-sm">
          <h3>Shodan</h3>
          <KV
            rows={[
              ["Open ports", r.shodan.ports?.length ? r.shodan.ports.join(", ") : "none seen"],
              ["Hostnames", r.shodan.hostnames?.join(", ")],
              ["OS", r.shodan.os],
              ["Organization", r.shodan.org],
              ["Tags", r.shodan.tags?.join(", ")],
              ["Vulnerabilities", r.shodan.vulns?.length ? <span className="danger-text">{r.shodan.vulns.join(", ")}</span> : undefined],
              ["Last seen", r.shodan.last_update],
            ]}
          />
          <ExtLink href={`https://www.shodan.io/host/${encodeURIComponent(r.ip)}`}>Open in Shodan</ExtLink>
        </div>
      )}
      {r.censys && (
        <div className="stack-sm">
          <h3>Censys</h3>
          {r.censys.length === 0 ? (
            <p className="muted small">No services seen.</p>
          ) : (
            <KV rows={r.censys.map((c) => [`${c.port}/${c.transport_protocol}`, c.service_name] as [string, string])} />
          )}
          <ExtLink href={`https://search.censys.io/hosts/${encodeURIComponent(r.ip)}`}>Open in Censys</ExtLink>
        </div>
      )}
    </div>
  );
}
