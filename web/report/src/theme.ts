// The page's theme follows the system unless the reader picks one. A pick
// is kept in localStorage; picking System forgets it. ?theme=dark in the URL,
// or in its hash, wins over both without being kept, for screenshots and
// links. The page's shell sets data-theme before the app loads, the same
// way, so the page never flashes the wrong colors.

export type Theme = "system" | "light" | "dark";

export const STORAGE_KEY = "orc-report-theme";

const isTheme = (t: unknown): t is Theme => t === "system" || t === "light" || t === "dark";

export function themeFromURL(loc: { search: string; hash: string }): Theme | undefined {
  const hashQuery = loc.hash.includes("?") ? loc.hash.slice(loc.hash.indexOf("?") + 1) : "";
  const t = new URLSearchParams(loc.search).get("theme") ?? new URLSearchParams(hashQuery).get("theme");
  return isTheme(t) ? t : undefined;
}

export function storedTheme(): Theme {
  try {
    const t = localStorage.getItem(STORAGE_KEY);
    return isTheme(t) ? t : "system";
  } catch {
    // A page opened from disk may not be allowed storage.
    return "system";
  }
}

export function saveTheme(t: Theme): void {
  try {
    if (t === "system") localStorage.removeItem(STORAGE_KEY);
    else localStorage.setItem(STORAGE_KEY, t);
  } catch {
    // Not kept, but still applied.
  }
}

const darkQuery = () => window.matchMedia?.("(prefers-color-scheme: dark)");

export function resolveTheme(t: Theme): "light" | "dark" {
  if (t !== "system") return t;
  return darkQuery()?.matches ? "dark" : "light";
}

export function applyTheme(t: Theme): void {
  document.documentElement.dataset.theme = resolveTheme(t);
}

// watchSystem calls back when the system's theme changes, and returns a
// function that stops watching.
export function watchSystem(onChange: () => void): () => void {
  const q = darkQuery();
  if (!q) return () => {};
  q.addEventListener("change", onChange);
  return () => q.removeEventListener("change", onChange);
}
