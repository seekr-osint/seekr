import { Link } from "react-router-dom";

// 404 page (#625).
export function NotFound() {
  return (
    <div className="page">
      <div className="empty" style={{ paddingTop: 80 }}>
        <img src="/seekr-logo.png" alt="" width={96} style={{ opacity: 0.8 }} />
        <h1 style={{ marginTop: 12 }}>Page not found</h1>
        <p className="muted">Even seekr could not find what you were looking for.</p>
        <div className="row" style={{ marginTop: 12 }}>
          <Link className="btn primary" to="/people">
            Go to people
          </Link>
          <Link className="btn" to="/tools">
            Browse tools
          </Link>
        </div>
      </div>
    </div>
  );
}
