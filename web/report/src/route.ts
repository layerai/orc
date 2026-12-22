// The URL's hash keeps the view, the node in the details panel and the
// view's filters, so a link to the report opens where it was sent from:
// #/library?locale=de&node=asset.key_art[en].

export const VIEWS = ["overview", "plan", "graph", "library", "state"] as const;
export type View = (typeof VIEWS)[number];

export interface Route {
  view: View;
  node?: string;
  // params are the view's own: its search, filters and modes.
  params?: Record<string, string>;
}

export function parseRoute(hash: string): Route {
  const h = hash.replace(/^#\/?/, "");
  const q = h.indexOf("?");
  const path = q < 0 ? h : h.slice(0, q);
  const search = new URLSearchParams(q < 0 ? "" : h.slice(q + 1));
  const view = (VIEWS as readonly string[]).includes(path) ? (path as View) : "overview";
  const params: Record<string, string> = {};
  for (const [k, v] of search) {
    if (k !== "node" && k !== "theme" && v !== "") params[k] = v;
  }
  return { view, node: search.get("node") ?? undefined, params };
}

export function formatRoute(r: Route): string {
  const search = new URLSearchParams();
  for (const [k, v] of Object.entries(r.params ?? {}).sort(([a], [b]) => a.localeCompare(b))) {
    if (v !== "") search.set(k, v);
  }
  if (r.node) search.set("node", r.node);
  const query = search.toString();
  return "#/" + r.view + (query ? "?" + query : "");
}
