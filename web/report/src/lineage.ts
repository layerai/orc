import type { Node } from "./model";

// Lineage answers what a node is built from and what is built from it.
export class Lineage {
  private readonly deps = new Map<string, string[]>();
  private readonly dependents = new Map<string, string[]>();

  constructor(nodes: Node[]) {
    for (const n of nodes) {
      this.deps.set(n.id, n.deps ?? []);
      for (const d of n.deps ?? []) {
        const list = this.dependents.get(d) ?? [];
        list.push(n.id);
        this.dependents.set(d, list);
      }
    }
  }

  usedBy(id: string): string[] {
    return this.dependents.get(id) ?? [];
  }

  // of returns the node, everything it is built from, and everything built
  // from it.
  of(id: string): Set<string> {
    const seen = new Set([id]);
    const walk = (from: string, next: (id: string) => string[]) => {
      for (const o of next(from)) {
        if (!seen.has(o)) {
          seen.add(o);
          walk(o, next);
        }
      }
    };
    walk(id, (x) => this.deps.get(x) ?? []);
    walk(id, (x) => this.dependents.get(x) ?? []);
    return seen;
  }
}
