import { Link } from "react-router-dom";
import { TOOLS } from "../../lib/toolsRegistry";

export default function ToolsIndex() {
  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1>Tools</h1>
          <p className="subtitle">One-off lookups. Results can be saved to a person.</p>
        </div>
      </div>
      <div className="link-grid">
        {TOOLS.map((t) => (
          <Link key={t.id} to={`/tools/${t.id}`} className="link-tile">
            <strong className="row" style={{ gap: 6 }}>
              {t.icon} {t.label}
            </strong>
            <span className="meta">{t.description}</span>
          </Link>
        ))}
      </div>
    </div>
  );
}
