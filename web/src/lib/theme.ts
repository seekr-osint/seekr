export type ThemeMode = "system" | "light" | "dark";
export const ACCENTS = ["teal", "blue", "violet", "amber", "graphite"] as const;
export type Accent = (typeof ACCENTS)[number];

export const ACCENT_SWATCH: Record<Accent, string> = {
  teal: "#0b8a9c",
  blue: "#2463d1",
  violet: "#6d4fd6",
  amber: "#b8640a",
  graphite: "#4a5563",
};

const media = window.matchMedia("(prefers-color-scheme: dark)");

export function getThemeMode(): ThemeMode {
  return (localStorage.getItem("seekr.theme") as ThemeMode) || "system";
}

export function getAccent(): Accent {
  const a = localStorage.getItem("seekr.accent") as Accent;
  return ACCENTS.includes(a) ? a : "teal";
}

export function resolvedTheme(mode = getThemeMode()): "light" | "dark" {
  if (mode === "system") return media.matches ? "dark" : "light";
  return mode;
}

export function applyTheme() {
  document.documentElement.dataset.theme = resolvedTheme();
  document.documentElement.dataset.accent = getAccent();
  window.dispatchEvent(new Event("seekr:theme"));
}

export function setThemeMode(mode: ThemeMode) {
  localStorage.setItem("seekr.theme", mode);
  applyTheme();
}

export function setAccent(a: Accent) {
  localStorage.setItem("seekr.accent", a);
  applyTheme();
}

media.addEventListener("change", () => getThemeMode() === "system" && applyTheme());

/** Reads a CSS variable of the current theme (for canvas-based views). */
export function cssVar(name: string): string {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}
