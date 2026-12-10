import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { api, errorMessage } from "../lib/api";
import { Alert, Empty, Loading } from "../components/ui";

interface Entry {
  country: string;
  category: string;
  url: string;
  name: string;
  description: string;
}

const COUNTRIES: Record<string, string> = {
  ww: "Worldwide",
  us: "United States",
  uk: "United Kingdom",
  ca: "Canada",
  au: "Australia",
  de: "Germany",
  fr: "France",
  it: "Italy",
  se: "Sweden",
  ru: "Russia",
};
const CATEGORIES: Record<string, string> = {
  name: "Name",
  email: "Email",
  username: "Username",
  phone: "Phone",
  address: "Address",
  business: "Business",
  vin: "Vehicle",
  ip: "IP",
  domain: "Domain",
};

export default function Guide() {
  // The list lives on the server, where AI clients read it too (lookup_sites).
  const sites = useQuery({ queryKey: ["guide"], queryFn: () => api.get<Entry[]>("/guide"), staleTime: Infinity });
  const entries = sites.data ?? [];
  const [country, setCountry] = useState("");
  const [category, setCategory] = useState("");
  const [q, setQ] = useState("");
  const shown = useMemo(
    () =>
      entries.filter(
        (e) =>
          (!country || e.country === country) &&
          (!category || e.category === category) &&
          (!q || `${e.name} ${e.description} ${e.url}`.toLowerCase().includes(q.toLowerCase())),
      ),
    [entries, country, category, q],
  );
  const byCategory = Object.keys(CATEGORIES)
    .map((c) => ({ c, list: shown.filter((e) => e.category === c) }))
    .filter((g) => g.list.length);

  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1>Guide</h1>
          <p className="subtitle">External lookup services by country and by what you are searching with. Many are paid or need an account. AI clients can use them too (lookup_sites), through search results or by asking you to open one.</p>
        </div>
      </div>
      <div className="stack-sm" style={{ marginBottom: 20 }}>
        <div className="search-input" style={{ maxWidth: 360 }}>
          <Search />
          <input className="input" placeholder="Filter services" value={q} onChange={(e) => setQ(e.target.value)} />
        </div>
        <div className="chip-filter">
          <button className={!country ? "chip active" : "chip"} onClick={() => setCountry("")}>
            All countries
          </button>
          {Object.entries(COUNTRIES).map(([k, v]) => (
            <button key={k} className={country === k ? "chip active" : "chip"} onClick={() => setCountry(country === k ? "" : k)}>
              {v}
            </button>
          ))}
        </div>
        <div className="chip-filter">
          <button className={!category ? "chip active" : "chip"} onClick={() => setCategory("")}>
            Any input
          </button>
          {Object.entries(CATEGORIES).map(([k, v]) => (
            <button key={k} className={category === k ? "chip active" : "chip"} onClick={() => setCategory(category === k ? "" : k)}>
              {v}
            </button>
          ))}
        </div>
      </div>
      {sites.isError ? (
        <Alert tone="danger">{errorMessage(sites.error)}</Alert>
      ) : sites.isPending ? (
        <Loading />
      ) : byCategory.length === 0 ? (
        <Empty title="No services match" />
      ) : (
        <div className="stack">
          {byCategory.map(({ c, list }) => (
            <section key={c} className="stack-sm">
              <h3>
                {CATEGORIES[c]} <span className="muted small">({list.length})</span>
              </h3>
              <div className="link-grid">
                {list.map((e) => (
                  <a key={e.url + e.country} className="link-tile" href={e.url} target="_blank" rel="noopener noreferrer nofollow">
                    <strong>{e.name}</strong>
                    <span className="meta">
                      {COUNTRIES[e.country] ?? e.country.toUpperCase()}
                      {e.description && ` · ${e.description}`}
                    </span>
                  </a>
                ))}
              </div>
            </section>
          ))}
        </div>
      )}
    </div>
  );
}
