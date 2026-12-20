import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, errorMessage } from "../lib/api";
import { Alert, Button, Field } from "../components/ui";

export function Login({ setup }: { setup: boolean }) {
  const qc = useQueryClient();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setError("");
    if (setup && password !== confirm) {
      setError("Passwords do not match");
      return;
    }
    setBusy(true);
    try {
      await api.post(setup ? "/auth/setup" : "/auth/login", { username, password });
      await qc.invalidateQueries({ queryKey: ["info"] });
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="login-wrap">
      <form className="card login-card card-body stack" onSubmit={submit}>
        <div className="brand">
          <img src="/seekr-logo.png" alt="" />
          <h2>{setup ? "Create the first account" : "Sign in to seekr"}</h2>
          {setup && <p className="muted small" style={{ textAlign: "center" }}>Authentication is enabled and no user exists yet.</p>}
        </div>
        {error && <Alert tone="danger">{error}</Alert>}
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
