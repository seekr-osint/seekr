import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type ReactNode,
} from "react";
import { AlertTriangle, Check, Copy, ExternalLink as ExternalIcon, Info, X } from "lucide-react";
import { errorMessage, mediaUrl } from "../lib/api";

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: "primary" | "danger" | "ghost";
  size?: "sm";
  icon?: ReactNode;
  iconOnly?: boolean;
  loading?: boolean;
};

export function Button({ variant, size, icon, iconOnly, loading, className, children, disabled, ...rest }: ButtonProps) {
  const cls = ["btn", variant, size, iconOnly && "icon", className].filter(Boolean).join(" ");
  return (
    <button type="button" className={cls} disabled={disabled || loading} {...rest}>
      {loading ? <span className="spinner" /> : icon}
      {children}
    </button>
  );
}

export function Spinner({ large }: { large?: boolean }) {
  return <span className={large ? "spinner lg" : "spinner"} />;
}

export function Loading({ label = "Loading" }: { label?: string }) {
  return (
    <div className="loading-block">
      <Spinner /> {label}
    </div>
  );
}

export function Badge({ tone, children, title }: { tone?: "accent" | "success" | "danger" | "warning"; children: ReactNode; title?: string }) {
  return (
    // Long text (an AI client sometimes writes a sentence as a label) wraps
    // instead of running out of the row.
    <span className={["badge", tone, typeof children === "string" && children.length > 40 && "long"].filter(Boolean).join(" ")} title={title}>
      {children}
    </span>
  );
}

export function Empty({ icon, title, children }: { icon?: ReactNode; title: string; children?: ReactNode }) {
  return (
    <div className="empty">
      {icon}
      <h3>{title}</h3>
      {children && <div>{children}</div>}
    </div>
  );
}

export function Alert({ tone = "info", children }: { tone?: "info" | "danger" | "warning"; children: ReactNode }) {
  return (
    <div className={`alert ${tone}`}>
      {tone === "info" ? <Info /> : <AlertTriangle />}
      <div>{children}</div>
    </div>
  );
}

export function Field({ label, hint, children, className }: { label: string; hint?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <div className={["field", className].filter(Boolean).join(" ")}>
      <label>{label}</label>
      {children}
      {hint && <div className="hint">{hint}</div>}
    </div>
  );
}

export function Card({ title, actions, children, bodyless }: { title?: ReactNode; actions?: ReactNode; children: ReactNode; bodyless?: boolean }) {
  return (
    <section className="card">
      {(title || actions) && (
        <div className="card-header">
          <h3>{title}</h3>
          {actions && <div className="row">{actions}</div>}
        </div>
      )}
      {bodyless ? children : <div className="card-body">{children}</div>}
    </section>
  );
}

export function Dialog({
  title,
  onClose,
  children,
  footer,
  wide,
}: {
  title: ReactNode;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  wide?: boolean;
}) {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);
  return (
    <div className="dialog-backdrop" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div className={wide ? "dialog wide" : "dialog"} role="dialog" aria-modal="true">
        <div className="dialog-header">
          <h3>{title}</h3>
          <Button variant="ghost" size="sm" iconOnly icon={<X />} onClick={onClose} aria-label="Close" />
        </div>
        <div className="dialog-body">{children}</div>
        {footer && <div className="dialog-footer">{footer}</div>}
      </div>
    </div>
  );
}

export function Tabs<T extends string>({
  tabs,
  active,
  onChange,
}: {
  tabs: { id: T; label: string; count?: number; icon?: ReactNode }[];
  active: T;
  onChange: (id: T) => void;
}) {
  return (
    <div className="tabs" role="tablist">
      {tabs.map((t) => (
        <button key={t.id} role="tab" aria-selected={active === t.id} className={active === t.id ? "tab active" : "tab"} onClick={() => onChange(t.id)}>
          {t.icon}
          {t.label}
          {t.count !== undefined && t.count > 0 && <span className="count">{t.count}</span>}
        </button>
      ))}
    </div>
  );
}

export function Segmented<T extends string>({ options, value, onChange }: { options: { id: T; label: string }[]; value: T; onChange: (v: T) => void }) {
  return (
    <div className="segmented">
      {options.map((o) => (
        <button key={o.id} className={value === o.id ? "active" : ""} onClick={() => onChange(o.id)} type="button">
          {o.label}
        </button>
      ))}
    </div>
  );
}

// ---------- toasts ----------

type Toast = { id: number; text: string; error?: boolean };
const ToastCtx = createContext<(text: string, error?: boolean) => void>(() => {});

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([]);
  const next = useRef(1);
  const push = useCallback((text: string, error?: boolean) => {
    const id = next.current++;
    setToasts((t) => [...t, { id, text, error }]);
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), error ? 6000 : 3000);
  }, []);
  return (
    <ToastCtx.Provider value={push}>
      {children}
      <div className="toasts" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={t.error ? "toast error" : "toast"}>
            {t.error ? <AlertTriangle size={16} color="var(--danger)" /> : <Check size={16} color="var(--accent)" />}
            <span className="break">{t.text}</span>
          </div>
        ))}
      </div>
    </ToastCtx.Provider>
  );
}

export const useToast = () => useContext(ToastCtx);

// ---------- confirm ----------

type ConfirmOpts = { title: string; body?: ReactNode; confirm?: string; danger?: boolean };
const ConfirmCtx = createContext<(o: ConfirmOpts) => Promise<boolean>>(async () => false);

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<(ConfirmOpts & { resolve: (v: boolean) => void }) | null>(null);
  const ask = useCallback((o: ConfirmOpts) => new Promise<boolean>((resolve) => setState({ ...o, resolve })), []);
  const close = (v: boolean) => {
    state?.resolve(v);
    setState(null);
  };
  return (
    <ConfirmCtx.Provider value={ask}>
      {children}
      {state && (
        <Dialog
          title={state.title}
          onClose={() => close(false)}
          footer={
            <>
              <Button onClick={() => close(false)}>Cancel</Button>
              <Button variant={state.danger ? "danger" : "primary"} onClick={() => close(true)} autoFocus>
                {state.confirm ?? "Confirm"}
              </Button>
            </>
          }
        >
          {state.body ?? <p className="muted">This cannot be undone.</p>}
        </Dialog>
      )}
    </ConfirmCtx.Provider>
  );
}

export const useConfirm = () => useContext(ConfirmCtx);

// ---------- misc ----------

// copyText copies to the clipboard. navigator.clipboard exists only on HTTPS
// and localhost, so seekr opened over plain http (a NAS on the LAN or over
// Tailscale) falls back to a hidden textarea and execCommand("copy").
export async function copyText(text: string): Promise<void> {
  if (window.isSecureContext && navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // fall through
    }
  }
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.setAttribute("readonly", "");
  ta.style.position = "fixed";
  ta.style.top = "0";
  ta.style.left = "0";
  ta.style.opacity = "0";
  document.body.appendChild(ta);
  const active = document.activeElement as HTMLElement | null;
  ta.focus();
  ta.select();
  ta.setSelectionRange(0, text.length);
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } finally {
    ta.remove();
    active?.focus?.();
  }
  if (!ok) throw new Error("Copy failed: select the text and press Ctrl+C");
}

export function CopyButton({ text, label }: { text: string; label?: string }) {
  const [done, setDone] = useState(false);
  const toast = useToast();
  return (
    <Button
      variant="ghost"
      size="sm"
      iconOnly={!label}
      title="Copy"
      icon={done ? <Check /> : <Copy />}
      onClick={() => {
        copyText(text).then(
          () => {
            setDone(true);
            setTimeout(() => setDone(false), 1200);
          },
          (e) => toast(errorMessage(e), true),
        );
      }}
    >
      {label}
    </Button>
  );
}

export function ExtLink({ href, children, icon = true }: { href: string; children?: ReactNode; icon?: boolean }) {
  if (!/^https?:\/\//i.test(href) && !/^(viber|mailto):/i.test(href)) {
    return <span>{children ?? href}</span>;
  }
  return (
    <a href={href} target="_blank" rel="noopener noreferrer nofollow" className="break">
      {children ?? href}
      {icon && <ExternalIcon size={11} style={{ marginLeft: 3, verticalAlign: -1 }} />}
    </a>
  );
}

export function initials(name: string) {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  return ((parts[0][0] ?? "") + (parts.length > 1 ? parts[parts.length - 1][0] : "")).toUpperCase();
}

export function Avatar({ name, mediaId, url, size, square }: { name: string; mediaId?: string; url?: string; size?: "sm" | "lg"; square?: boolean }) {
  const [failed, setFailed] = useState(false);
  const src = mediaId ? mediaUrl(mediaId) : url;
  return (
    <span className={["avatar", size, square && "square"].filter(Boolean).join(" ")}>
      {src && !failed ? <img src={src} alt="" referrerPolicy="no-referrer" onError={() => setFailed(true)} loading="lazy" /> : initials(name)}
    </span>
  );
}

export function TagInput({ value, onChange, placeholder, suggestions = [] }: { value: string[]; onChange: (v: string[]) => void; placeholder?: string; suggestions?: string[] }) {
  const [draft, setDraft] = useState("");
  const listId = useRef("tags-" + Math.random().toString(36).slice(2)).current;
  const add = (v: string) => {
    const t = v.trim().replace(/,$/, "");
    if (t && !value.some((x) => x.toLowerCase() === t.toLowerCase())) onChange([...value, t]);
    setDraft("");
  };
  return (
    <div className="stack-sm">
      <input
        className="input"
        value={draft}
        list={listId}
        placeholder={placeholder ?? "Type and press Enter"}
        onChange={(e) => (e.target.value.endsWith(",") ? add(e.target.value) : setDraft(e.target.value))}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            add(draft);
          } else if (e.key === "Backspace" && !draft && value.length) {
            onChange(value.slice(0, -1));
          }
        }}
        onBlur={() => draft && add(draft)}
      />
      <datalist id={listId}>
        {suggestions.filter((s) => !value.includes(s)).map((s) => (
          <option key={s} value={s} />
        ))}
      </datalist>
      {value.length > 0 && (
        <div className="row wrap">
          {value.map((t) => (
            <button key={t} type="button" className="badge" onClick={() => onChange(value.filter((x) => x !== t))} title="Remove">
              {t} <X />
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function useLocalStorage<T>(key: string, initial: T): [T, (v: T) => void] {
  const [v, setV] = useState<T>(() => {
    try {
      const raw = localStorage.getItem(key);
      return raw === null ? initial : (JSON.parse(raw) as T);
    } catch {
      return initial;
    }
  });
  const set = useCallback(
    (nv: T) => {
      setV(nv);
      try {
        localStorage.setItem(key, JSON.stringify(nv));
      } catch {
        /* storage unavailable */
      }
    },
    [key],
  );
  return [v, set];
}
