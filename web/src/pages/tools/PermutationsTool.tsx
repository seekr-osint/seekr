import { useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { api } from "../../lib/api";
import { Button, CopyButton, Field } from "../../components/ui";
import { ToolPage, ToolResult } from "../../components/tool";

interface Result {
  usernames: string[];
  emails: string[];
}

export default function PermutationsTool() {
  const [f, setF] = useState({ first: "", middle: "", last: "", nickname: "", year: "", domain: "" });
  const [query, setQuery] = useState("");
  const q = useQuery({
    queryKey: ["tool", "permutations", query],
    queryFn: () => api.get<Result>(`/tools/permutations?${query}`),
    enabled: !!query,
    staleTime: Infinity,
    retry: false,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setQuery(new URLSearchParams(f).toString());
  };
  const set = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value });
  return (
    <ToolPage title="Username permutations" description="Likely usernames and email addresses for a name. Nothing is sent anywhere; check the candidates with the username scan.">
      <form className="card card-body stack" onSubmit={submit}>
        <div className="form-grid">
          <Field label="First name">
            <input className="input" value={f.first} onChange={set("first")} autoFocus />
          </Field>
          <Field label="Last name">
            <input className="input" value={f.last} onChange={set("last")} />
          </Field>
          <Field label="Middle name">
            <input className="input" value={f.middle} onChange={set("middle")} />
          </Field>
          <Field label="Nickname">
            <input className="input" value={f.nickname} onChange={set("nickname")} />
          </Field>
          <Field label="Birth year" hint="Adds variants like jdoe90.">
            <input className="input" value={f.year} maxLength={4} onChange={set("year")} />
          </Field>
          <Field label="Email domain" hint="Optional, e.g. gmail.com or the employer's domain.">
            <input className="input" value={f.domain} onChange={set("domain")} />
          </Field>
        </div>
        <div>
          <Button type="submit" variant="primary" disabled={!(f.first || f.last || f.nickname).trim()} loading={q.isFetching}>
            Generate
          </Button>
        </div>
      </form>
      <ToolResult q={q}>
        {(r) => (
          <div className="grid-2">
            <List title="Usernames" items={r.usernames} link={(u) => `/tools/username?q=${encodeURIComponent(u)}`} />
            {r.emails.length > 0 && <List title="Email addresses" items={r.emails} link={(e) => `/tools/email?q=${encodeURIComponent(e)}`} />}
          </div>
        )}
      </ToolResult>
    </ToolPage>
  );
}

function List({ title, items, link }: { title: string; items: string[]; link: (v: string) => string }) {
  return (
    <div className="card">
      <div className="card-header">
        <h2>
          {title} ({items.length})
        </h2>
        <CopyButton text={items.join("\n")} />
      </div>
      <div className="list" style={{ maxHeight: 520, overflow: "auto" }}>
        {items.map((v) => (
          <div key={v} className="list-item">
            <code className="grow break">{v}</code>
            <Link className="small" to={link(v)}>
              check
            </Link>
          </div>
        ))}
      </div>
    </div>
  );
}
