import { Suspense, lazy, useRef, useState, type ComponentType, type ReactNode } from "react";
import { BookOpen, Maximize2, Minimize2, X } from "lucide-react";
import { TOOLS } from "../lib/toolsRegistry";
import { Button, Loading, useLocalStorage } from "../components/ui";

interface App {
  id: string;
  label: string;
  icon: ReactNode;
  component: ComponentType;
}

const APPS: App[] = [
  ...TOOLS.map((t) => ({ id: t.id, label: t.label, icon: t.icon, component: t.component })),
  { id: "guide", label: "Guide", icon: <BookOpen />, component: lazy(() => import("./Guide")) },
];

interface Win {
  key: number;
  app: string;
  x: number;
  y: number;
  w: number;
  h: number;
  max?: boolean;
}

/**
 * A free-form workspace: open several tools side by side in movable,
 * resizable windows. The layout is kept in localStorage.
 */
export default function Desktop() {
  const [wins, setWins] = useLocalStorage<Win[]>("seekr.desktop", []);
  const [focus, setFocus] = useState<number | null>(null);
  const area = useRef<HTMLDivElement>(null);

  const update = (key: number, patch: Partial<Win>) => setWins(wins.map((w) => (w.key === key ? { ...w, ...patch } : w)));
  const raise = (key: number) => {
    setFocus(key);
    const w = wins.find((x) => x.key === key);
    if (w && wins[wins.length - 1].key !== key) setWins([...wins.filter((x) => x.key !== key), w]);
  };
  const open = (app: string) => {
    const n = wins.length;
    const key = Date.now();
    const rect = area.current?.getBoundingClientRect();
    const w = Math.min(720, (rect?.width ?? 900) - 40);
    const h = Math.min(560, (rect?.height ?? 700) - 40);
    setWins([...wins, { key, app, x: 20 + (n % 6) * 28, y: 20 + (n % 6) * 28, w, h }]);
    setFocus(key);
  };

  const drag = (e: React.PointerEvent, win: Win, mode: "move" | "resize") => {
    if ((e.target as HTMLElement).closest("button")) return;
    e.preventDefault();
    raise(win.key);
    const sx = e.clientX;
    const sy = e.clientY;
    const start = { ...win };
    let latest = start;
    const el = (e.currentTarget as HTMLElement).closest(".window") as HTMLElement;
    const maxX = area.current?.clientWidth ?? 2000;
    const maxY = area.current?.clientHeight ?? 2000;
    const onMove = (ev: PointerEvent) => {
      const dx = ev.clientX - sx;
      const dy = ev.clientY - sy;
      latest =
        mode === "move"
          ? { ...start, x: Math.min(Math.max(0, start.x + dx), maxX - 120), y: Math.min(Math.max(0, start.y + dy), maxY - 40) }
          : { ...start, w: Math.max(320, start.w + dx), h: Math.max(200, start.h + dy) };
      // Move the element directly while dragging; commit state on release.
      Object.assign(el.style, { left: `${latest.x}px`, top: `${latest.y}px`, width: `${latest.w}px`, height: `${latest.h}px` });
    };
    const onUp = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      setWins(
        (JSON.parse(localStorage.getItem("seekr.desktop") || "[]") as Win[]).map((w) => (w.key === win.key ? { ...latest, max: false } : w)),
      );
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
  };

  return (
    <div className="page full">
      <div className="desktop-launcher">
        {APPS.map((a) => (
          <Button key={a.id} size="sm" variant="ghost" icon={a.icon} onClick={() => open(a.id)}>
            {a.label}
          </Button>
        ))}
      </div>
      <div className="desktop" ref={area}>
        {wins.length === 0 && (
          <div className="desktop-empty">
            <img src="/seekr-icon.png" alt="" />
            <span>Open tools from the bar above to use several of them side by side.</span>
          </div>
        )}
        {wins.map((w) => {
          const app = APPS.find((a) => a.id === w.app);
          if (!app) return null;
          const C = app.component;
          const style = w.max ? { left: 0, top: 0, right: 0, bottom: 0, width: "auto", height: "auto" } : { left: w.x, top: w.y, width: w.w, height: w.h };
          return (
            <div key={w.key} className={focus === w.key ? "window focused" : "window"} style={style} onPointerDown={() => focus !== w.key && raise(w.key)}>
              <div className="window-titlebar" onPointerDown={(e) => !w.max && drag(e, w, "move")} onDoubleClick={() => update(w.key, { max: !w.max })}>
                {app.icon}
                <span className="truncate" style={{ flex: 1 }}>
                  {app.label}
                </span>
                <Button size="sm" variant="ghost" iconOnly icon={w.max ? <Minimize2 /> : <Maximize2 />} title={w.max ? "Restore" : "Maximize"} onClick={() => update(w.key, { max: !w.max })} />
                <Button size="sm" variant="ghost" iconOnly icon={<X />} title="Close" onClick={() => setWins(wins.filter((x) => x.key !== w.key))} />
              </div>
              <div className="window-body">
                <Suspense fallback={<Loading />}>
                  <C />
                </Suspense>
              </div>
              {!w.max && <div className="window-resize" onPointerDown={(e) => drag(e, w, "resize")} />}
            </div>
          );
        })}
      </div>
    </div>
  );
}
