import type { Payload } from "./model";

// POLL_MS is how often a served page asks whether the project changed.
const POLL_MS = 2000;

// watch reloads a served page when the project it shows changes: after a
// build, or an edit to its files. A page read from disk never asks.
export function watch(live: Payload["live"], reload = () => location.reload()) {
  if (!live) return;
  const tick = async () => {
    try {
      const res = await fetch(live.poll, { cache: "no-store" });
      if (res.ok && (await res.text()) !== live.version) {
        reload();
        return;
      }
    } catch {
      // The server stopped; keep the page as it is, and keep asking.
    }
    setTimeout(tick, POLL_MS);
  };
  setTimeout(tick, POLL_MS);
}
