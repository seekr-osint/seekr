import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, errorMessage } from "../lib/api";
import { Button, Card, Field, useToast } from "./ui";

type SSO = {
  enabled: boolean;
  issuer: string;
  client_id: string;
  client_secret_set: boolean;
  name: string;
  auto_create: boolean;
  allowed_domain: string;
  redirect_uri: string;
};

/** Sign in with an OpenID Connect provider. Admin only. */
export function SSOCard() {
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: ["sso"], queryFn: () => api.get<SSO>("/auth/oidc") });
  const [draft, setDraft] = useState<Partial<SSO> & { client_secret?: string }>({});
  const cur = q.data;
  const v = <K extends keyof SSO>(k: K): SSO[K] | undefined => (k in draft ? (draft[k] as SSO[K]) : cur?.[k]);
  const save = useMutation({
    mutationFn: (body: Record<string, unknown>) => api.put<SSO>("/auth/oidc", body),
    onSuccess: (r) => {
      qc.setQueryData(["sso"], r);
      qc.invalidateQueries({ queryKey: ["info"] });
      setDraft({});
      toast("Single sign-on saved");
    },
    onError: (e) => toast(errorMessage(e), true),
  });

  const submit = () =>
    save.mutate({
      enabled: v("enabled") ?? false,
      issuer: v("issuer") ?? "",
      client_id: v("client_id") ?? "",
      client_secret: draft.client_secret,
      name: v("name") ?? "",
      auto_create: v("auto_create") ?? false,
      allowed_domain: v("allowed_domain") ?? "",
    });

  return (
    <Card title="Single sign-on">
      {!cur ? (
        <div className="muted">{q.isError ? errorMessage(q.error) : "Loading…"}</div>
      ) : (
        <div className="stack">
          <p className="muted small" style={{ margin: 0 }}>
            Let people sign in with your identity provider (OpenID Connect, such as Keycloak, Authentik, Entra ID or Google Workspace). Register this redirect address with the provider:{" "}
            <code style={{ wordBreak: "break-all" }}>{cur.redirect_uri}</code>
          </p>
          <label className="row" style={{ gap: 8 }}>
            <input type="checkbox" checked={v("enabled") ?? false} onChange={(e) => setDraft({ ...draft, enabled: e.target.checked })} />
            <span>Sign-in with single sign-on is on</span>
          </label>
          <div className="grid-2">
            <Field label="Issuer URL" hint="Must use https (http is accepted only for localhost).">
              <input className="input" value={v("issuer") ?? ""} onChange={(e) => setDraft({ ...draft, issuer: e.target.value })} placeholder="https://login.example.org/realms/seekr" />
            </Field>
            <Field label="Client ID">
              <input className="input" value={v("client_id") ?? ""} onChange={(e) => setDraft({ ...draft, client_id: e.target.value })} />
            </Field>
            <Field label="Client secret" hint={cur.client_secret_set ? "Saved. Type a new one to replace it." : "Stored encrypted."}>
              <input className="input" type="password" autoComplete="new-password" value={draft.client_secret ?? ""} onChange={(e) => setDraft({ ...draft, client_secret: e.target.value })} />
            </Field>
            <Field label="Button label">
              <input className="input" value={v("name") ?? ""} onChange={(e) => setDraft({ ...draft, name: e.target.value })} placeholder="Single sign-on" />
            </Field>
            <Field label="Only this email domain" hint="Optional, such as example.org. The email must be verified.">
              <input className="input" value={v("allowed_domain") ?? ""} onChange={(e) => setDraft({ ...draft, allowed_domain: e.target.value })} placeholder="example.org" />
            </Field>
          </div>
          <label className="row" style={{ gap: 8 }}>
            <input type="checkbox" checked={v("auto_create") ?? false} onChange={(e) => setDraft({ ...draft, auto_create: e.target.checked })} />
            <span>Create an account on first sign-in (as a member, never an admin)</span>
          </label>
          <p className="muted small" style={{ margin: 0 }}>
            Accounts are matched by username: the provider's preferred username, or the part of the email before @. Anyone the provider signs in can take the account of the same name, so only use an identity provider you control.
          </p>
          <div className="row" style={{ gap: 8 }}>
            <Button variant="primary" loading={save.isPending} onClick={submit}>
              Save
            </Button>
          </div>
        </div>
      )}
    </Card>
  );
}
