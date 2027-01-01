import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeftRight } from "lucide-react";
import { api, enc, errorMessage } from "../../lib/api";
import { Alert, Button, Loading } from "../../components/ui";
import { Counterparties, WalletSummary, type CryptoResult, type WalletFlows } from "../../components/wallet";
import { SaveToPerson, saveItem, ToolForm, ToolPage, ToolResult, useLookup } from "../../components/tool";

export default function CryptoTool() {
  const [value, setValue] = useState("");
  const [input, setInput] = useState("");
  const [showFlows, setShowFlows] = useState(false);
  const q = useLookup<CryptoResult>("crypto", input, (v) => `/tools/crypto/${enc(v)}`);
  const flows = useQuery({
    queryKey: ["tool", "crypto-flows", input],
    queryFn: () => api.get<WalletFlows>(`/tools/crypto/${enc(input)}/flows`),
    enabled: showFlows && !!input,
    retry: false,
    staleTime: Infinity,
  });
  return (
    <ToolPage
      title="Crypto wallet"
      description="Balance and activity of a Bitcoin, Ethereum, Litecoin, Dogecoin or Nano address, and who it transacted with, from public blockchain explorers."
    >
      <ToolForm
        value={value}
        onChange={setValue}
        onSubmit={(v) => {
          setShowFlows(false);
          setInput(v);
        }}
        placeholder="bc1… / 0x… / L… / D… / nano_…"
        loading={q.isFetching}
      />
      <ToolResult q={q}>
        {(r) => (
          <div className="stack">
            <div className="card card-body stack">
              <WalletSummary r={r} />
              <div>
                <SaveToPerson label="Save wallet to person" save={saveItem("crypto", r.address, `${r.chain} wallet`, { chain: r.chain })} />
              </div>
            </div>
            {r.chain !== "xmr" && (
              <div className="card card-body stack">
                {!showFlows ? (
                  <div className="row wrap">
                    <Button icon={<ArrowLeftRight />} onClick={() => setShowFlows(true)}>
                      Load transactions
                    </Button>
                    <span className="small muted">
                      Lists the addresses this wallet sent to and received from, and marks those that belong to people in seekr. Saved wallets do this with
                      “Look up” on the person's identifier, and seekr then suggests links between people whose wallets transacted.
                    </span>
                  </div>
                ) : flows.isLoading ? (
                  <Loading label="Reading transactions" />
                ) : flows.isError ? (
                  <Alert tone="warning">{errorMessage(flows.error)}</Alert>
                ) : (
                  flows.data && <Counterparties flows={flows.data} />
                )}
              </div>
            )}
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}
