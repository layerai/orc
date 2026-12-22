import type { Item } from "./layout";
import { groupOf, type Node, type Status } from "./model";

// Declarations stand for their instances in the graph: one box per
// kind.name, with how many instances it has and where they stand.

// WORST orders statuses by how much they need attention; a declaration
// shows its instances' worst.
export const WORST: Status[] = ["changed", "stale", "new", "in-review", "in-flight", "current", "input", "retired"];

export interface Decl extends Item {
  instances: Node[];
  statuses: [Status, number][];
}

export function groupsOf(nodes: Node[]): Map<string, Node[]> {
  const m = new Map<string, Node[]>();
  for (const n of nodes) {
    const g = groupOf(n);
    const list = m.get(g);
    if (list) list.push(n);
    else m.set(g, [n]);
  }
  return m;
}

// declarations folds nodes, in dependency order, into their declarations,
// in an order that keeps each after what it depends on.
export function declarations(nodes: Node[]): Decl[] {
  const groups = groupsOf(nodes.filter((n) => n.status !== "retired"));
  const groupOfID = new Map<string, string>();
  for (const [g, ns] of groups) for (const n of ns) groupOfID.set(n.id, g);

  const out: Decl[] = [];
  for (const [g, ns] of groups) {
    const deps = new Set<string>();
    const counts = new Map<Status, number>();
    for (const n of ns) {
      counts.set(n.status, (counts.get(n.status) ?? 0) + 1);
      for (const d of n.deps ?? []) {
        const dg = groupOfID.get(d);
        if (dg && dg !== g) deps.add(dg);
      }
    }
    const statuses = WORST.filter((s) => counts.has(s)).map((s) => [s, counts.get(s)!] as [Status, number]);
    out.push({
      id: g,
      kind: ns[0]!.kind,
      status: statuses[0]?.[0] ?? "input",
      deps: [...deps],
      label: ns.length > 1 ? `${g}  ×${ns.length}` : g,
      instances: ns,
      statuses,
    });
  }

  // Groups appear in the order of their first instance, which can come
  // before a dependency's group in rare projects; order them so each
  // follows what it depends on.
  const byID = new Map(out.map((d) => [d.id, d]));
  const done = new Set<string>();
  const sorted: Decl[] = [];
  const visit = (d: Decl, path: Set<string>) => {
    if (done.has(d.id) || path.has(d.id)) return;
    path.add(d.id);
    for (const dep of d.deps ?? []) {
      const x = byID.get(dep);
      if (x) visit(x, path);
    }
    done.add(d.id);
    sorted.push(d);
  };
  for (const d of out) visit(d, new Set());
  return sorted;
}

// slice keeps the nodes in one slice of the axes, such as locale=de, and
// the nodes that have no such axis, which every slice shares.
export function slice(nodes: Node[], picks: Record<string, string>): Node[] {
  const keys = Object.entries(picks).filter(([, v]) => v);
  if (!keys.length) return nodes;
  return nodes.filter((n) => keys.every(([k, v]) => n.axes?.[k] === undefined || n.axes[k] === v));
}
