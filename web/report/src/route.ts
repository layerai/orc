// The URL's hash keeps the view and the node in the details panel, so a
// link to the report can point at either: #/graph?node=asset.key_art[en].

export const VIEWS = ["overview", "graph", "library", "state"] as const;
export type View = (typeof VIEWS)[number];

export interface Route {
  view: View;
  node?: string;
}

export function parseRoute(hash: string): Route {
  const h = hash.replace(/^#\/?/, "");
  const q = h.indexOf("?");
  const path = q < 0 ? h : h.slice(0, q);
  const params = new URLSearchParams(q < 0 ? "" : h.slice(q + 1));
  const view = (VIEWS as readonly string[]).includes(path) ? (path as View) : "overview";
  return { view, node: params.get("node") ?? undefined };
}

export function formatRoute(r: Route): string {
  const params = new URLSearchParams();
  if (r.node) params.set("node", r.node);
  const query = params.toString();
  return "#/" + r.view + (query ? "?" + query : "");
}
