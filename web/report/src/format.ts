// Formatting shared by the views.

export function bytes(n: number): string {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return (i ? n.toFixed(1) : String(n)) + " " + units[i];
}

// short is the start of a hash's hex, enough to tell hashes apart.
export function short(hash: string | undefined): string {
  if (!hash) return "";
  const hex = hash.includes(":") ? hash.slice(hash.indexOf(":") + 1) : hash;
  return truncate(hex, 13);
}

export function truncate(s: string, n: number): string {
  const chars = Array.from(s);
  if (chars.length <= n) return s;
  return chars.slice(0, n - 1).join("").trim() + "…";
}

// publishing names what orc publish would do with a deliverable, in words
// that do not echo its build status.
export function publishing(action: string): string {
  switch (action) {
    case "current":
      return "published";
    case "publish":
      return "ready";
    case "update":
      return "ready to update";
    case "resume":
      return "publishing";
    case "retire":
      return "to retire";
  }
  return action;
}

// metric shows whole numbers as they are and others to four significant
// digits.
export function metric(values: Record<string, number>, name: string): string {
  const v = values[name];
  if (v === undefined) return "";
  if (Number.isInteger(v) && Math.abs(v) < 1e15) return String(v);
  return String(Number(v.toPrecision(4)));
}

export function duration(from: string, to: string): string {
  const ms = Date.parse(to) - Date.parse(from);
  if (!Number.isFinite(ms) || ms < 0) return "";
  const s = Math.round(ms / 1000);
  if (s < 60) return s + "s";
  const m = Math.floor(s / 60);
  if (m < 60) return m + "m " + (s % 60) + "s";
  return Math.floor(m / 60) + "h " + (m % 60) + "m";
}

export function when(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function day(iso: string): string {
  return iso.slice(0, 10);
}

export function pairs(values: Record<string, string> | undefined): string[] {
  if (!values) return [];
  return Object.keys(values)
    .sort()
    .map((k) => `${k}: ${values[k]}`);
}

// safeURL returns a URL the page may link to: only https, which is what
// plugins and publishers report.
export function safeURL(url: string | undefined): string | undefined {
  if (!url) return undefined;
  try {
    return new URL(url).protocol === "https:" ? url : undefined;
  } catch {
    return undefined;
  }
}
