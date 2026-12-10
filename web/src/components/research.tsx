import { useQuery } from "@tanstack/react-query";
import { Copy } from "lucide-react";
import { Link } from "react-router-dom";
import { api, enc, errorMessage } from "../lib/api";
import { Alert, Button, copyText, Dialog, Loading, useToast } from "./ui";

/** Shows the research_person prompt for an AI client connected over MCP. */
export function ResearchDialog({ personId, onClose }: { personId: string; onClose: () => void }) {
  const toast = useToast();
  const q = useQuery({
    queryKey: ["mcp-prompt", "research_person", personId],
    queryFn: () => api.get<{ text: string }>(`/mcp/prompts/research_person?person_id=${enc(personId)}`),
  });
  const copy = (text: string) => copyText(text).then(() => toast("Copied"), (e) => toast(errorMessage(e), true));
  return (
    <Dialog
      title="Research with AI"
      wide
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Close</Button>
          <Button variant="primary" icon={<Copy />} disabled={!q.data} onClick={() => q.data && copy(q.data.text)}>
            Copy prompt
          </Button>
        </>
      }
    >
      <div className="stack">
        <p className="muted small">
          An AI client connected to seekr over MCP (Claude Desktop, Claude Code and others) can read this person's report, search the web and social media, read
          pages and add what it finds as <strong>suggestions</strong> for you to review. Connect it under{" "}
          <Link to="/settings?tab=access" onClick={onClose}>
            Settings → Access & AI
          </Link>{" "}
          with a token that can write, then pick the <code>research_person</code> prompt in the client or paste the text below.
        </p>
        <p className="muted small">
          X, Instagram, Facebook, LinkedIn and similar sites show little without a login. An admin can save a login for them under{" "}
          <Link to="/settings?tab=access" onClick={onClose}>
            Settings → Site logins
          </Link>
          ; the AI then reads those pages as that account, without ever seeing its cookies. Every lookup is rate limited and written to the audit log.
        </p>
        {q.isLoading && <Loading />}
        {q.error && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
        {q.data && <pre className="code-block">{q.data.text}</pre>}
      </div>
    </Dialog>
  );
}
