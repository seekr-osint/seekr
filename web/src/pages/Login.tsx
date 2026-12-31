import { useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api, errorMessage } from "../lib/api";
import type { Info } from "../lib/types";
import { Alert, Button, Field } from "../components/ui";

const SSO_ERRORS: Record<string, string> = {
  error: "Single sign-on failed. Try again, or ask an admin to check the settings.",
  "no-account": "No account exists for this sign-in. Ask an admin to create one.",
};

export function Login({ setup }: { setup: boolean }) {
  const qc = useQueryClient();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // Set when the password was right and a second factor is needed.
  const [challenge, setChallenge] = useState("");
  const [code, setCode] = useState("");
  const [useRecovery, setUseRecovery] = useState(false);
  const info = useQuery({ queryKey: ["info"], queryFn: () => api.get<Info>("/info"), staleTime: 60_000 });
  const sso = info.data?.sso;
  const ssoKey = new URLSearchParams(window.location.search).get("sso") ?? "";
  const ssoError = SSO_ERRORS[ssoKey] ?? "";

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setError("");
    if (setup && password !== confirm) {
      setError("Passwords do not match");
      return;
    }
    setBusy(true);
    try {
      const res = await api.post<{ two_factor_required?: boolean; challenge?: string }>(setup ? "/auth/setup" : "/auth/login", { username, password });
      if (res?.two_factor_required && res.challenge) {
        setChallenge(res.challenge);
        setPassword("");
        return;
      }
      await qc.invalidateQueries({ queryKey: ["info"] });
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const submitCode = async (e: FormEvent) => {
    e.preventDefault();
    setError("");
    setBusy(true);
    try {
      await api.post("/auth/login/2fa", useRecovery ? { challenge, recovery_code: code } : { challenge, code });
      await qc.invalidateQueries({ queryKey: ["info"] });
    } catch (err) {
      setError(errorMessage(err));
      if (errorMessage(err).includes("sign in again")) {
        setChallenge("");
        setCode("");
      }
    } finally {
      setBusy(false);
    }
  };

  if (challenge) {
    return (
      <div className="login-wrap">
        <form className="card login-card card-body stack" onSubmit={submitCode}>
          <div className="brand">
            <img src="/seekr-logo.png" alt="" />
            <h2>{useRecovery ? "Recovery code" : "Enter your code"}</h2>
            <p className="muted small" style={{ textAlign: "center" }}>
              {useRecovery ? "One of the recovery codes you saved. It works once." : "The 6-digit code from your authenticator app."}
            </p>
          </div>
          {error && <Alert tone="danger">{error}</Alert>}
          <Field label={useRecovery ? "Recovery code" : "Code"}>
            <input
              className="input"
              autoFocus
              autoComplete="one-time-code"
              inputMode={useRecovery ? "text" : "numeric"}
              value={code}
              onChange={(e) => setCode(useRecovery ? e.target.value : e.target.value.replace(/\D/g, "").slice(0, 6))}
            />
          </Field>
          <Button type="submit" variant="primary" loading={busy} disabled={!code}>
            Sign in
          </Button>
          <button
            type="button"
            className="btn ghost"
            onClick={() => {
              setUseRecovery(!useRecovery);
              setCode("");
              setError("");
            }}
          >
            {useRecovery ? "Use the app code instead" : "Use a recovery code"}
          </button>
        </form>
      </div>
    );
  }

  return (
    <div className="login-wrap">
      <form className="card login-card card-body stack" onSubmit={submit}>
        <div className="brand">
          <img src="/seekr-logo.png" alt="" />
          <h2>{setup ? "Create the first account" : "Sign in to seekr"}</h2>
          {setup && <p className="muted small" style={{ textAlign: "center" }}>Authentication is enabled and no user exists yet.</p>}
        </div>
        {error && <Alert tone="danger">{error}</Alert>}
        {ssoError && <Alert tone="danger">{ssoError}</Alert>}
        {sso && !setup && (
          <>
            <Button type="button" onClick={() => (window.location.href = "/api/auth/oidc/start")}>
              Sign in with {sso.name}
            </Button>
            <div className="muted small" style={{ textAlign: "center" }}>
              or with a username and password
            </div>
          </>
        )}
        <Field label="Username">
          <input className="input" autoFocus autoComplete="username" value={username} onChange={(e) => setUsername(e.target.value)} />
        </Field>
        <Field label="Password" hint={setup ? "At least 8 characters" : undefined}>
          <input className="input" type="password" autoComplete={setup ? "new-password" : "current-password"} value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        {setup && (
          <Field label="Confirm password">
            <input className="input" type="password" autoComplete="new-password" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
          </Field>
        )}
        <Button type="submit" variant="primary" loading={busy} disabled={!username || !password}>
          {setup ? "Create account" : "Sign in"}
        </Button>
      </form>
    </div>
  );
}
