import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { RefreshCw, UserPlus } from "lucide-react";
import { api, enc, errorMessage } from "../../lib/api";
import type { Identity, Person } from "../../lib/types";
import { Alert, Button, CopyButton, Field, Loading, Segmented, useToast } from "../../components/ui";
import { ToolPage } from "../../components/tool";

const LOCALE_NAMES: Record<string, string> = { us: "United States", gb: "United Kingdom", de: "Germany", fr: "France", se: "Sweden" };

export default function IdentityTool() {
  const [locale, setLocale] = useState("us");
  const [gender, setGender] = useState<"" | "female" | "male">("");
  const [n, setN] = useState(0);
  const [saving, setSaving] = useState(false);
  const nav = useNavigate();
  const toast = useToast();
  const q = useQuery({
    queryKey: ["tool", "identity", locale, gender, n],
    queryFn: () => api.get<{ identity: Identity; locales: string[] }>(`/tools/identity?locale=${locale}&gender=${gender}`),
    staleTime: Infinity,
  });
  const id = q.data?.identity;

  const save = async () => {
    if (!id) return;
    setSaving(true);
    try {
      const p = await api.post<Person>("/people", {
        name: id.name,
        kind: "sockpuppet",
        gender: id.gender === "female" ? "Female" : id.gender === "male" ? "Male" : "",
        birthday: id.birthday,
        nationality: id.country,
        summary: id.bio,
        notes: `Password: ${id.password}`,
        tags: ["sock puppet"],
      });
      for (const u of id.usernames) await api.post(`/people/${enc(p.id)}/items`, { kind: "username", value: u, source: "generated", confidence: 100 });
      await api.post(`/people/${enc(p.id)}/items`, { kind: "occupation", value: id.occupation, source: "generated", confidence: 100 });
      await api.post(`/people/${enc(p.id)}/items`, { kind: "address", value: id.city + ", " + id.country, source: "generated", confidence: 100 });
      nav(`/people/${p.id}`);
    } catch (e) {
      toast(errorMessage(e), true);
    } finally {
      setSaving(false);
    }
  };

  const rows: [string, string][] = id
    ? [
        ["Name", id.name],
        ["Gender", id.gender],
        ["Birthday", `${id.birthday} (${id.age})`],
        ["City", `${id.city}, ${id.country}`],
        ["Occupation", id.occupation],
        ["Usernames", id.usernames.join(", ")],
        ["Password", id.password],
        ["Bio", id.bio],
      ]
    : [];

  return (
    <ToolPage title="Sock puppet generator" description="A consistent fake identity for research accounts. Save it to keep track of which accounts belong to which puppet.">
      <div className="row wrap">
        <Field label="Country">
          <select className="select" value={locale} onChange={(e) => setLocale(e.target.value)}>
            {(q.data?.locales ?? Object.keys(LOCALE_NAMES)).map((l) => (
              <option key={l} value={l}>
                {LOCALE_NAMES[l] ?? l}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Gender">
          <Segmented
            value={gender}
            onChange={setGender}
            options={[
              { id: "", label: "Any" },
              { id: "female", label: "Female" },
              { id: "male", label: "Male" },
            ]}
          />
        </Field>
      </div>
      {q.isLoading ? (
        <Loading />
      ) : q.isError ? (
        <Alert tone="danger">{errorMessage(q.error)}</Alert>
      ) : (
        <div className="card">
          {rows.map(([k, v]) => (
            <div key={k} className="list-item">
              <span className="muted" style={{ width: 110 }}>
                {k}
              </span>
              <span className="grow break">{k === "Password" ? <code>{v}</code> : v}</span>
              <div className="actions">
                <CopyButton text={k === "Birthday" ? id!.birthday : v} />
              </div>
            </div>
          ))}
        </div>
      )}
      <div className="row">
        <Button icon={<RefreshCw />} onClick={() => setN(n + 1)}>
          Generate another
        </Button>
        <Button variant="primary" icon={<UserPlus />} loading={saving} disabled={!id} onClick={save}>
          Save as sock puppet
        </Button>
      </div>
      <p className="faint small">Photos are not generated. Use a picture you have the rights to, or none.</p>
    </ToolPage>
  );
}
