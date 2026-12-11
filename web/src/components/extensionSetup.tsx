import { Download } from "lucide-react";
import { Card, CopyButton } from "./ui";

/** How to install the seekr capture browser extension. */
export function ExtensionSetup() {
  const origin = window.location.origin;
  return (
    <Card
      title="Browser extension"
      actions={
        <a className="btn sm" href="/api/extension.zip" download>
          <Download /> Download
        </a>
      }
    >
      <div className="stack">
        <p className="muted small">
          Capture the page you are looking at in your own browser, logged in as you are, straight into seekr: the page as it appears after its scripts ran, plus a
          screenshot. The extension also lists the pages an AI client asked you to visit (<em>Pages to visit</em> on a person's Evidence tab); capturing one answers
          the request, and the AI can read it. Nothing is automated: you browse, so sites see a normal visit.
        </p>
        <ol className="small" style={{ paddingLeft: 18, margin: 0 }}>
          <li>Download the extension and unzip it.</li>
          <li>
            <strong>Chrome, Edge, Brave:</strong> open <code>chrome://extensions</code>, turn on <em>Developer mode</em>, click <em>Load unpacked</em> and choose the{" "}
            <code>seekr-capture</code> folder. <strong>Firefox:</strong> open <code>about:debugging#/runtime/this-firefox</code>, click <em>Load Temporary Add-on</em> and
            choose <code>manifest.json</code> (Firefox removes it when it restarts).
          </li>
          <li>
            Create an API token with <em>Read &amp; write</em> scope above, named e.g. "Browser extension".
          </li>
          <li>
            Click the extension's icon and connect it to <code>{origin}</code> <CopyButton text={origin} /> with the token. It asks for permission to reach this server
            and nothing else.
          </li>
        </ol>
        <p className="muted small">
          A capture contains what your account sees on that page. Captures are stored like any other evidence, with SHA-256 hashes, and are marked as captured in your
          browser.
        </p>
      </div>
    </Card>
  );
}
