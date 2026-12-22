import { groupOf, type Node } from "./model";

// The search the library and the header share: fuzzy terms over what a node
// says about itself, and key:value filters (status:stale, locale:de,
// target:reels) over its fields and axes.

// fuzzy scores how well a term matches a text, or returns -1 when the text
// does not hold the term's letters in order. Both are lowercase. A
// substring beats scattered letters, and letters at the start of words or
// next to each other beat letters apart.
export function fuzzy(term: string, text: string): number {
  if (!term) return 0;

  const at = text.indexOf(term);
  if (at >= 0) return 1000 + (boundary(text, at) ? 200 : 0) - Math.min(at, 100) + term.length * 10;

  let score = 0;
  let last = -2;
  let i = 0;
  for (let j = 0; j < text.length && i < term.length; j++) {
    if (text[j] !== term[i]) continue;
    score += 1;
    if (j === last + 1) score += 6;
    if (boundary(text, j)) score += 8;
    if (last >= 0) score -= Math.min(j - last - 1, 10) * 0.5;
    last = j;
    i++;
  }
  if (i < term.length) return -1;

  // Letters strewn across a long text match almost anything.
  return score > term.length * 2 ? score : -1;
}

function boundary(text: string, i: number): boolean {
  return i === 0 || !/[a-z0-9]/.test(text[i - 1]!);
}

export interface Query {
  terms: string[];
  filters: [string, string][];
}

// parseQuery splits what a person typed into terms and key:value filters.
export function parseQuery(q: string): Query {
  const out: Query = { terms: [], filters: [] };
  for (const token of q.toLowerCase().trim().split(/\s+/)) {
    if (!token) continue;
    const m = /^([a-z_][a-z0-9_]*):(.+)$/.exec(token);
    if (m) out.filters.push([m[1]!, m[2]!]);
    else out.terms.push(token);
  }
  return out;
}

// valueOf returns what a node has for a dimension a filter or facet names:
// one of its fields, or one of its axes.
export function valueOf(n: Node, key: string): string | undefined {
  switch (key) {
    case "kind":
      return n.kind;
    case "status":
      return n.status;
    case "group":
    case "declaration":
      return groupOf(n);
    case "target":
      return n.target ?? n.axes?.target;
    case "plugin":
      return n.plugin ?? n.built_by;
    case "model":
      return n.model;
    case "recipe":
      return n.recipe;
    case "publisher":
      return n.publisher;
    case "id":
      return n.id;
    default:
      return n.axes?.[key] ?? n.labels?.[key];
  }
}

// Index holds each node's text to search, in lowercase, built once.
export class Index {
  private readonly ids = new Map<string, string>();
  private readonly texts = new Map<string, string>();

  constructor(readonly nodes: Node[]) {
    for (const n of nodes) {
      this.ids.set(n.id, n.id.toLowerCase());
      this.texts.set(
        n.id,
        [
          n.prompt,
          n.text,
          ...Object.values(n.text_fields ?? {}),
          n.target,
          n.plugin,
          n.model,
          n.recipe,
          n.publisher,
          ...(n.inputs ?? []),
          ...Object.entries(n.labels ?? {}).map(([k, v]) => `${k}=${v}`),
        ]
          .filter(Boolean)
          .join(" \u0000 ")
          .toLowerCase(),
      );
    }
  }

  // score returns how well a node matches a query, or -1 when it does not.
  score(n: Node, q: Query): number {
    for (const [key, want] of q.filters) {
      const v = valueOf(n, key)?.toLowerCase();
      if (v === undefined || !v.includes(want)) return -1;
    }
    let total = 0;
    for (const t of q.terms) {
      const s = Math.max(fuzzy(t, this.ids.get(n.id) ?? "") * 1.5, fuzzy(t, this.texts.get(n.id) ?? ""));
      if (s < 0) return -1;
      total += s;
    }
    return total;
  }

  // search returns the nodes that match, best first; with no terms, in the
  // order given.
  search(q: Query, nodes: Node[] = this.nodes): Node[] {
    const scored: [Node, number][] = [];
    for (const n of nodes) {
      const s = this.score(n, q);
      if (s >= 0) scored.push([n, s]);
    }
    if (q.terms.length) scored.sort((a, b) => b[1] - a[1]);
    return scored.map(([n]) => n);
  }
}

// Facets are the dimensions the library filters on, with the values each
// takes, picked as a set per dimension.
export type Picks = Record<string, Set<string>>;

export function facetKeys(nodes: Node[]): string[] {
  const axes = new Set<string>();
  for (const n of nodes) for (const k of Object.keys(n.axes ?? {})) axes.add(k);
  axes.delete("target");
  const keys = ["kind", "status", ...[...axes].sort(), "target", "plugin", "model"];
  return keys.filter((k) => nodes.some((n) => valueOf(n, k) !== undefined));
}

export function matchesPicks(n: Node, picks: Picks, except?: string): boolean {
  for (const [key, values] of Object.entries(picks)) {
    if (key === except || values.size === 0) continue;
    const v = valueOf(n, key);
    if (v === undefined || !values.has(v)) return false;
  }
  return true;
}

// counts returns, for each facet, how many nodes take each value, counting
// only nodes that pass the other facets' picks, so the counts follow them.
export function counts(nodes: Node[], keys: string[], picks: Picks): Map<string, Map<string, number>> {
  const out = new Map<string, Map<string, number>>();
  for (const key of keys) {
    const m = new Map<string, number>();
    for (const n of nodes) {
      if (!matchesPicks(n, picks, key)) continue;
      const v = valueOf(n, key);
      if (v !== undefined) m.set(v, (m.get(v) ?? 0) + 1);
    }
    out.set(key, m);
  }
  return out;
}

// Picks travel in the URL as key=a,b.
export function picksFrom(params: Record<string, string>, keys: string[]): Picks {
  const out: Picks = {};
  for (const k of keys) {
    const v = params[k];
    if (v) out[k] = new Set(v.split(","));
  }
  return out;
}
