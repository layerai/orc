import type { Change, Plan } from "./model";

// What the plan view and the overview say about a plan, worked out once.

export interface Cause {
  // id is the change the build starts from: a changed input, an output
  // built for the first time, or one whose own declaration changed.
  id: string;
  change?: Change;
  // tree holds the rebuilds the cause leads to, each under what it comes
  // through; roots come straight from the cause.
  tree: Branch[];
  count: number;
}

export interface Branch {
  change: Change;
  children: Branch[];
}

export const BUILDS = new Set(["create", "rebuild"]);

// causesOf groups the rebuilds by root cause, biggest first, with a cause
// whose rebuilds are only itself (a declaration edited, or a new output)
// left out: those are listed on their own.
export function causesOf(plan: Plan): Cause[] {
  const byID = new Map(plan.changes.map((c) => [c.id, c]));
  const led = new Map<string, Change[]>();
  for (const c of plan.changes) {
    if (c.action !== "rebuild") continue;
    for (const cause of c.causes ?? []) {
      if (cause === c.id) continue;
      led.set(cause, [...(led.get(cause) ?? []), c]);
    }
  }

  const out: Cause[] = [];
  for (const [id, changes] of led) {
    const placed = new Set<string>();
    const grow = (from: string): Branch[] => {
      const branches: Branch[] = [];
      for (const c of changes) {
        if (placed.has(c.id) || !c.because?.includes(from)) continue;
        placed.add(c.id);
        branches.push({ change: c, children: [] });
      }
      for (const b of branches) b.children = grow(b.change.id);
      return branches;
    };
    const tree = grow(id);
    // A rebuild that comes through something the plan does not rebuild
    // still belongs to the cause.
    for (const c of changes) {
      if (!placed.has(c.id)) {
        placed.add(c.id);
        tree.push({ change: c, children: grow(c.id) });
      }
    }
    out.push({ id, change: byID.get(id), tree, count: changes.length });
  }

  return out.sort((a, b) => b.count - a.count || a.id.localeCompare(b.id));
}

// headline says in one sentence what a build would do and why.
export function headline(plan: Plan | undefined): string {
  if (!plan) return "";
  const s = plan.summary;
  const changed = plan.changes.filter((c) => c.action === "changed").length;
  const own = plan.changes.filter((c) => c.action === "rebuild" && c.causes?.length === 1 && c.causes[0] === c.id).length;
  const parts: string[] = [];
  if (s.rebuild) {
    const why = [changed && plural(changed, "input changed", "inputs changed"), own && plural(own, "declaration changed", "declarations changed")]
      .filter(Boolean)
      .join(" and ");
    parts.push(plural(s.rebuild, "output is out of date", "outputs are out of date") + (why ? ` because ${why}` : ""));
  }
  if (s.create) parts.push(plural(s.create, "output is new", "outputs are new"));
  if (s.resume) parts.push(plural(s.resume, "job waits to be collected", "jobs wait to be collected"));
  if (s.import) parts.push(plural(s.import, "output is imported", "outputs are imported"));
  if (s.retire) parts.push(plural(s.retire, "output is retired", "outputs are retired"));
  const reviews = plan.changes.filter((c) => c.action === "review").length;
  if (reviews) parts.push(plural(reviews, "output asks for a review", "outputs ask for a review"));
  if (!parts.length) return "Everything is up to date: orc build has nothing to do.";
  const text = parts.join(", ");
  return text[0]!.toUpperCase() + text.slice(1) + ".";
}

function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}
