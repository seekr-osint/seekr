import { useState } from "react";
import { enc } from "../../lib/api";
import { Alert, Badge, ExtLink } from "../../components/ui";
import { KV } from "../../components/results";
import { SaveToPerson, saveItem, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

interface Result {
  address: string;
  chain: string;
  balance: number;
  total_received: number;
  total_sent: number;
  transactions: number;
  unit: string;
  explorers: Record<string, string>;
  error?: string;
}

export default function CryptoTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const q = useLookup<Result>("crypto", input, (v) => `/tools/crypto/${enc(v)}`);
  return (
    <ToolPage title="Crypto wallet" description="Balance and activity of a Bitcoin, Ethereum, Litecoin or Dogecoin address from public blockchain explorers (BlockCypher).">
      <ToolForm value={value} onChange={setValue} onSubmit={setInput} placeholder="bc1… / 0x… / L… / D…" loading={q.isFetching} />
      <ToolResult q={q}>
        {(r) => (
          <div className="card card-body stack">
            <div className="row">
              <code className="break grow">{r.address}</code>
              <Badge tone="accent">{r.chain}</Badge>
            </div>
            {r.error ? (
              <Alert tone="warning">{r.error}</Alert>
            ) : (
              <KV
                rows={[
                  ["Balance", `${r.balance} ${r.unit}`],
                  ["Received", `${r.total_received} ${r.unit}`],
                  ["Sent", `${r.total_sent} ${r.unit}`],
                  ["Transactions", String(r.transactions)],
                ]}
              />
            )}
            <div className="row wrap small">
              <span className="muted">Explorers:</span>
              {Object.entries(r.explorers ?? {}).map(([n, u]) => (
                <ExtLink key={n} href={u}>
                  {n}
                </ExtLink>
              ))}
            </div>
            <div>
              <SaveToPerson label="Save wallet to person" save={saveItem("crypto", r.address, `${r.chain} wallet`, { chain: r.chain })} />
            </div>
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
