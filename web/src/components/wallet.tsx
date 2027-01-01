import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { api } from "../lib/api";
import { formatDate } from "../lib/format";
import { Alert, Badge, ExtLink } from "./ui";
import { KV } from "./results";

export interface CryptoResult {
  address: string;
  chain: string;
  balance: number;
  total_received: number;
  total_sent: number;
  transactions: number;
  /** Nano only: sent to the account but not yet received. */
  receivable?: number;
  unit: string;
  explorers: Record<string, string>;
  error?: string;
}

export interface Counterparty {
  address: string;
  sent: Record<string, number>;
  received: Record<string, number>;
  txs: number;
  first?: string;
  last?: string;
}

export interface WalletFlows {
  address: string;
  chain: string;
  source: string;
  counterparties: Counterparty[];
  txs_scanned: number;
  truncated: boolean;
  skipped_large: number;
}

/** The stored lookup of a crypto wallet identifier. */
export interface WalletLookup {
  wallet: CryptoResult;
  flows?: WalletFlows;
  flows_error?: string;
}

interface WalletOwner {
  address: string;
  item_id: string;
  person_id: string;
  person_name: string;
}

const EXPLORER: Record<string, string> = {
  btc: "https://mempool.space/address/",
  ltc: "https://litecoinspace.org/address/",
  eth: "https://etherscan.io/address/",
  doge: "https://blockchair.com/dogecoin/address/",
  xno: "https://nanexplorer.com/nano/account/",
};

function walletRows(r: CryptoResult): [string, string][] {
  if (r.chain === "xno") {
    // A Nano node keeps no running totals; receivable is what waits to be received.
    return [
      ["Balance", `${r.balance} ${r.unit}`],
      ["Receivable", `${r.receivable ?? 0} ${r.unit}`],
      ["Blocks", String(r.transactions)],
    ];
  }
  return [
    ["Balance", `${r.balance} ${r.unit}`],
    ["Received", `${r.total_received} ${r.unit}`],
    ["Sent", `${r.total_sent} ${r.unit}`],
    ["Transactions", String(r.transactions)],
  ];
}

export function WalletSummary({ r }: { r: CryptoResult }) {
  return (
    <div className="stack-sm">
      <div className="row">
        <code className="break grow">{r.address}</code>
        <Badge tone="accent">{r.chain}</Badge>
      </div>
      {r.error ? (
        <Alert tone="warning">{r.error}</Alert>
      ) : (
        <KV rows={walletRows(r)} />
      )}
      <div className="row wrap small">
        <span className="muted">Explorers:</span>
        {Object.entries(r.explorers ?? {}).map(([n, u]) => (
          <ExtLink key={n} href={u}>
            {n}
          </ExtLink>
        ))}
      </div>
    </div>
  );
}

const amounts = (m: Record<string, number>) =>
  Object.entries(m)
    .filter(([, v]) => v > 0)
    .map(([unit, v]) => `${v.toLocaleString(undefined, { maximumFractionDigits: 8 })} ${unit}`)
    .join(", ");

const short = (a: string) => (a.length > 18 ? `${a.slice(0, 10)}…${a.slice(-6)}` : a);

/**
 * Lists who a wallet transacted with. Addresses that are wallets of people
 * in seekr are marked and listed first.
 */
export function Counterparties({ flows, ownerOf }: { flows: WalletFlows; ownerOf?: string }) {
  const addresses = useMemo(() => flows.counterparties.map((c) => c.address), [flows]);
  const owners = useQuery({
    queryKey: ["wallet-owners", flows.address, addresses.length, addresses[0]],
    queryFn: () => api.post<WalletOwner[]>("/tools/crypto-owners", { addresses }),
    enabled: addresses.length > 0,
    staleTime: 30_000,
  });
  const [knownOnly, setKnownOnly] = useState(false);
  const byAddr = useMemo(() => {
    const m = new Map<string, WalletOwner[]>();
    for (const o of owners.data ?? []) {
      const k = o.address.toLowerCase();
      m.set(k, [...(m.get(k) ?? []), o]);
    }
    return m;
  }, [owners.data]);
  const rows = flows.counterparties
    .map((c) => ({ c, owners: (byAddr.get(c.address.toLowerCase()) ?? []).filter((o) => o.person_id !== ownerOf) }))
    .filter((r) => !knownOnly || r.owners.length > 0)
    .sort((a, b) => Number(b.owners.length > 0) - Number(a.owners.length > 0));
  const known = flows.counterparties.filter((c) => (byAddr.get(c.address.toLowerCase()) ?? []).some((o) => o.person_id !== ownerOf)).length;

  return (
    <div className="stack-sm">
      <div className="row wrap">
        <h3 style={{ margin: 0 }}>Counterparties ({flows.counterparties.length})</h3>
        {known > 0 && <Badge tone="accent">{known} belong to people in seekr</Badge>}
        <span className="spacer" />
        <label className="row small" style={{ gap: 6 }}>
          <input type="checkbox" checked={knownOnly} onChange={(e) => setKnownOnly(e.target.checked)} />
          Only known people
        </label>
      </div>
      <p className="small muted" style={{ margin: 0 }}>
        From the last {flows.txs_scanned} transactions ({flows.source}){flows.truncated && ", older ones not read"}
        {flows.skipped_large > 0 && `; ${flows.skipped_large} with more than 20 parties (exchange batches, CoinJoins) skipped`}. An address that paid this wallet is
        often an exchange or payment service rather than a person, and payments to a new address of the same owner (change) look like payments to someone else.
      </p>
      {rows.length === 0 ? (
        <p className="muted small">{knownOnly ? "None of the counterparties is a wallet of a person in seekr." : "No transactions found."}</p>
      ) : (
        <div className="table-wrap card">
          <table className="table">
            <thead>
              <tr>
                <th>Address</th>
                <th>Sent to it</th>
                <th>Received from it</th>
                <th style={{ textAlign: "right" }}>Txs</th>
                <th>Period</th>
              </tr>
            </thead>
            <tbody>
              {rows.slice(0, 200).map(({ c, owners }) => (
                <tr key={c.address}>
                  <td>
                    <div className="row wrap" style={{ gap: 6 }}>
                      {EXPLORER[flows.chain] ? (
                        <ExtLink href={EXPLORER[flows.chain] + c.address}>
                          <span className="mono">{short(c.address)}</span>
                        </ExtLink>
                      ) : (
                        <span className="mono">{short(c.address)}</span>
                      )}
                      {owners.map((o) => (
                        <Link key={o.item_id} to={`/people/${o.person_id}?tab=identifiers`}>
                          <Badge tone="accent">{o.person_name}</Badge>
                        </Link>
                      ))}
                    </div>
                  </td>
                  <td className="nowrap">{amounts(c.sent) || <span className="faint">—</span>}</td>
                  <td className="nowrap">{amounts(c.received) || <span className="faint">—</span>}</td>
                  <td style={{ textAlign: "right" }}>{c.txs}</td>
                  <td className="muted nowrap small">
                    {c.first ? (c.first.slice(0, 10) === c.last?.slice(0, 10) ? formatDate(c.first) : `${formatDate(c.first)} – ${formatDate(c.last)}`) : "unconfirmed"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {rows.length > 200 && <p className="small faint">Showing 200 of {rows.length}.</p>}
    </div>
  );
}

/** Stored wallet lookup on a crypto identifier. */
export function WalletLookupView({ r, personId }: { r: WalletLookup; personId?: string }) {
  return (
    <div className="stack">
      <WalletSummary r={r.wallet} />
      {r.flows_error && <Alert tone="warning">Transactions could not be loaded: {r.flows_error}</Alert>}
      {r.flows && <Counterparties flows={r.flows} ownerOf={personId} />}
    </div>
  );
}
