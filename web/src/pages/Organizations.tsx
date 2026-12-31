import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Building, Plus, Search } from "lucide-react";
import { api, errorMessage } from "../lib/api";
import type { Organization } from "../lib/types";
import { relativeTime } from "../lib/format";
import { Alert, Badge, Button, Dialog, Empty, Field, Loading, useToast } from "../components/ui";

export const ORG_KINDS = ["Company", "School", "University", "Club", "Government", "Non-profit", "Online community", "Other"];

export default function Organizations() {
  const nav = useNavigate();
  const [q, setQ] = useState("");
  const [creating, setCreating] = useState(false);
  const orgs = useQuery({ queryKey: ["organizations"], queryFn: () => api.get<Organization[]>("/organizations") });
  const shown = (orgs.data ?? []).filter((o) => !q || [o.name, o.kind, o.location, o.description, ...o.tags].join(" ").toLowerCase().includes(q.toLowerCase()));

  return (
    <div className="page">
      <div className="page-header">
        <div>
          <h1>Organizations</h1>
          <p className="subtitle">Employers, schools, clubs and groups people belong to.</p>
        </div>
        <div className="page-actions">
          <Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)}>
            New organization
          </Button>
        </div>
      </div>
      {(orgs.data?.length ?? 0) > 0 && (
        <div className="search-input" style={{ maxWidth: 420, marginBottom: 12 }}>
          <Search />
          <input className="input" placeholder="Filter" value={q} onChange={(e) => setQ(e.target.value)} />
        </div>
      )}
      <div className="card">
        {orgs.isLoading ? (
          <Loading />
        ) : orgs.isError ? (
          <div className="card-body">
            <Alert tone="danger">{errorMessage(orgs.error)}</Alert>
          </div>
        ) : shown.length === 0 ? (
          <Empty icon={<Building />} title={q ? "No matches" : "No organizations yet"}>
            {q ? "Try another filter." : "Create one here or from the Relations tab of a person."}
          </Empty>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Type</th>
                  <th>Location</th>
                  <th style={{ textAlign: "right" }}>Members</th>
                  <th>Updated</th>
                </tr>
              </thead>
              <tbody>
                {shown.map((o) => (
                  <tr key={o.id} className="clickable" onClick={() => nav(`/organizations/${o.id}`)}>
                    <td>
                      <strong>{o.name}</strong>
                      {o.tags.length > 0 && (
                        <span className="row wrap" style={{ gap: 4, display: "inline-flex", marginLeft: 8 }}>
                          {o.tags.map((t) => (
                            <Badge key={t}>{t}</Badge>
                          ))}
                        </span>
                      )}
                    </td>
                    <td className="muted">{o.kind}</td>
                    <td className="muted">{o.location}</td>
                    <td style={{ textAlign: "right" }}>{o.member_count}</td>
                    <td className="muted nowrap">{relativeTime(o.updated_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
      {creating && <NewOrgDialog onClose={() => setCreating(false)} onCreated={(o) => nav(`/organizations/${o.id}`)} />}
    </div>
  );
}

function NewOrgDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (o: Organization) => void }) {
  const [name, setName] = useState("");
  const [kind, setKind] = useState("Company");
  const qc = useQueryClient();
  const toast = useToast();
  const create = useMutation({
    mutationFn: () => api.post<Organization>("/organizations", { name, kind }),
    onSuccess: (o) => {
      qc.invalidateQueries({ queryKey: ["organizations"] });
      onCreated(o);
    },
    onError: (e) => toast(errorMessage(e), true),
  });
  return (
    <Dialog
      title="New organization"
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!name.trim()} loading={create.isPending} onClick={() => create.mutate()}>
            Create
          </Button>
        </>
      }
    >
      <form
        className="stack"
        onSubmit={(e) => {
          e.preventDefault();
          if (name.trim()) create.mutate();
        }}
      >
        <Field label="Name">
          <input className="input" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
        </Field>
        <Field label="Type">
          <select className="select" value={kind} onChange={(e) => setKind(e.target.value)}>
            {ORG_KINDS.map((k) => (
              <option key={k}>{k}</option>
            ))}
          </select>
        </Field>
        <button type="submit" hidden />
      </form>
    </Dialog>
  );
}
