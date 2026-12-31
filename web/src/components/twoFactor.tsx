import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import QRCode from "qrcode";
import { api, errorMessage } from "../lib/api";
import { Alert, Badge, Button, Card, CopyButton, Field, Loading, useToast } from "./ui";

type Status = { enabled: boolean; setup_pending: boolean };
type Setup = { secret: string; otpauth_url: string };

/** Turn two-factor login (an authenticator app code) on or off for the signed-in user. */
export function TwoFactorCard() {
  const qc = useQueryClient();
  const toast = useToast();
  const status = useQuery({ queryKey: ["2fa"], queryFn: () => api.get<Status>("/auth/2fa") });
  const [setup, setSetup] = useState<Setup | null>(null);
  const [code, setCode] = useState("");
  const [recovery, setRecovery] = useState<string[] | null>(null);
  const [password, setPassword] = useState("");
  const [qr, setQr] = useState("");

  const refresh = () => qc.invalidateQueries({ queryKey: ["2fa"] });
  const onErr = (e: unknown) => toast(errorMessage(e), true);

  const start = useMutation({
    mutationFn: () => api.post<Setup>("/auth/2fa/setup"),
    onSuccess: (s) => {
      setSetup(s);
      setCode("");
      refresh();
    },
    onError: onErr,
  });
  const enable = useMutation({
    mutationFn: () => api.post<{ recovery_codes: string[] }>("/auth/2fa/enable", { code }),
    onSuccess: (r) => {
      setSetup(null);
      setCode("");
      setRecovery(r.recovery_codes);
      refresh();
      toast("Two-factor login is on");
    },
    onError: onErr,
  });
  const disable = useMutation({
    mutationFn: () => api.post("/auth/2fa/disable", { password }),
    onSuccess: () => {
      setPassword("");
      setRecovery(null);
      refresh();
      toast("Two-factor login is off");
    },
    onError: onErr,
  });

  useEffect(() => {
    if (!setup) {
      setQr("");
      return;
    }
    let cancelled = false;
    QRCode.toDataURL(setup.otpauth_url, { width: 200, margin: 1 }).then((url) => {
      if (!cancelled) setQr(url);
    });
    return () => {
      cancelled = true;
    };
  }, [setup]);

  if (status.isLoading) return <Card title="Two-factor login">{<Loading />}</Card>;
  if (status.isError) return <Card title="Two-factor login"><Alert tone="danger">{errorMessage(status.error)}</Alert></Card>;
  const s = status.data!;

  return (
    <Card title="Two-factor login" actions={s.enabled ? <Badge tone="success">on</Badge> : <Badge>off</Badge>}>
      <div className="stack">
        {recovery && (
          <div className="stack-sm">
            <Alert tone="warning">
              Save these recovery codes somewhere safe. Each works once, if you lose the app. They are not shown again.
            </Alert>
            <pre style={{ margin: 0, fontSize: 14, lineHeight: 1.8, columnCount: 2 }}>{recovery.join("\n")}</pre>
            <div style={{ display: "flex", gap: 8 }}>
              <CopyButton text={recovery.join("\n")} label="Copy codes" />
              <Button onClick={() => setRecovery(null)}>I have saved them</Button>
            </div>
          </div>
        )}

        {!s.enabled && !setup && !recovery && (
          <div className="stack-sm">
            <p className="muted small" style={{ margin: 0 }}>
              Ask for a code from an authenticator app (Aegis, 1Password, Google Authenticator…) each time you sign in. A password alone then no longer opens the account.
            </p>
            <div>
              <Button variant="primary" onClick={() => start.mutate()} loading={start.isPending}>
                Set up
              </Button>
            </div>
          </div>
        )}

        {setup && (
          <div className="stack-sm">
            <p className="muted small" style={{ margin: 0 }}>
              Scan the code with your app, or enter the key by hand. Then type the 6-digit code it shows.
            </p>
            <div style={{ display: "flex", gap: 16, alignItems: "center", flexWrap: "wrap" }}>
              {qr && <img src={qr} alt="QR code for your authenticator app" width={200} height={200} style={{ background: "#fff", borderRadius: 8 }} />}
              <div className="stack-sm" style={{ minWidth: 0, flex: 1 }}>
                <Field label="Key">
                  <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
                    <code style={{ wordBreak: "break-all" }}>{setup.secret}</code>
                    <CopyButton text={setup.secret} />
                  </div>
                </Field>
              </div>
            </div>
            <Field label="Code from the app">
              <input
                className="input"
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                value={code}
                onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
                placeholder="123456"
                style={{ maxWidth: 160 }}
              />
            </Field>
            <p className="muted small" style={{ margin: 0 }}>
              The first sign-in with two-factor login needs the next code, not the one you enter here.
            </p>
            <div style={{ display: "flex", gap: 8 }}>
              <Button variant="primary" disabled={code.length !== 6} loading={enable.isPending} onClick={() => enable.mutate()}>
                Turn on
              </Button>
              <Button variant="ghost" onClick={() => setSetup(null)}>
                Cancel
              </Button>
            </div>
          </div>
        )}

        {s.enabled && !recovery && (
          <form
            className="stack-sm"
            onSubmit={(e) => {
              e.preventDefault();
              disable.mutate();
            }}
          >
            <p className="muted small" style={{ margin: 0 }}>
              Turning it off needs your password.
            </p>
            <input className="input" type="password" placeholder="Your password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" style={{ maxWidth: 260 }} />
            <div>
              <Button type="submit" variant="danger" disabled={!password} loading={disable.isPending}>
                Turn off
              </Button>
            </div>
          </form>
        )}
      </div>
    </Card>
  );
}
