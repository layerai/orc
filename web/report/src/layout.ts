import type { Status } from "./model";
import { truncate } from "./format";

// Graph layout sizes, in SVG user units.
export const BOX_WIDTH = 300;
export const BOX_HEIGHT = 26;
const COL_GAP = 90;
const ROW_GAP = 10;
const MARGIN = 16;

// LABEL_CHARS is how many characters of a label fit in a box.
const LABEL_CHARS = 44;

// SWEEPS is how many times rows are reordered to bring each node near its
// neighbors.
const SWEEPS = 6;

// Item is what the layout places: a node, or a declaration standing for
// its instances.
export interface Item {
  id: string;
  kind: string;
  status: Status;
  deps?: string[];
  label?: string;
}

export interface Box {
  id: string;
  label: string;
  kind: string;
  status: Status;
  x: number;
  y: number;
}

export interface Edge {
  from: string;
  to: string;
  d: string;
}

export interface Layout {
  width: number;
  height: number;
  boxes: Box[];
  edges: Edge[];
}

// layoutGraph places the nodes for drawing: one column per dependency depth,
// inputs on the left and deliverables on the right, each column ordered to
// keep edges short. Nodes come in dependency order; retired ones are left
// out.
export function layoutGraph(nodes: Item[]): Layout {
  const byID = new Map<string, Item>();
  for (const n of nodes) if (n.status !== "retired") byID.set(n.id, n);

  // A node's column is the length of the longest path to it from an input.
  const rank = new Map<string, number>();
  const columns: string[][] = [];
  for (const n of nodes) {
    if (!byID.has(n.id)) continue;
    let r = 0;
    for (const dep of n.deps ?? []) {
      const d = rank.get(dep);
      if (d !== undefined) r = Math.max(r, d + 1);
    }
    rank.set(n.id, r);
    while (columns.length <= r) columns.push([]);
    columns[r].push(n.id);
  }

  const deps = (id: string) => (byID.get(id)?.deps ?? []).filter((d) => byID.has(d));
  const dependents = new Map<string, string[]>();
  for (const id of byID.keys()) {
    for (const dep of deps(id)) {
      const list = dependents.get(dep) ?? [];
      list.push(id);
      dependents.set(dep, list);
    }
  }

  const pos = new Map<string, number>();
  const place = (col: string[]) => col.forEach((id, i) => pos.set(id, i));
  columns.forEach(place);

  // Barycenter ordering: sort each column by the mean row of its neighbors
  // in the column before it, sweeping right, then left.
  const reorder = (col: string[], neighbors: (id: string) => string[]) => {
    const center = new Map<string, number>();
    for (const id of col) {
      const others = neighbors(id);
      center.set(
        id,
        others.length ? others.reduce((sum, o) => sum + (pos.get(o) ?? 0), 0) / others.length : (pos.get(id) ?? 0),
      );
    }
    col.sort((a, b) => center.get(a)! - center.get(b)!);
    place(col);
  };
  for (let i = 0; i < SWEEPS; i++) {
    if (i % 2 === 0) {
      for (let c = 1; c < columns.length; c++) reorder(columns[c], deps);
    } else {
      for (let c = columns.length - 2; c >= 0; c--) reorder(columns[c], (id) => dependents.get(id) ?? []);
    }
  }

  const rows = Math.max(0, ...columns.map((c) => c.length));
  const layout: Layout = {
    width: 2 * MARGIN + columns.length * BOX_WIDTH + Math.max(columns.length - 1, 0) * COL_GAP,
    height: 2 * MARGIN + rows * BOX_HEIGHT + Math.max(rows - 1, 0) * ROW_GAP,
    boxes: [],
    edges: [],
  };

  const xy = new Map<string, [number, number]>();
  columns.forEach((col, c) => {
    // Center each column against the tallest one.
    const offset = Math.floor(((rows - col.length) * (BOX_HEIGHT + ROW_GAP)) / 2);
    col.forEach((id, i) => {
      const x = MARGIN + c * (BOX_WIDTH + COL_GAP);
      const y = MARGIN + offset + i * (BOX_HEIGHT + ROW_GAP);
      xy.set(id, [x, y]);
      const n = byID.get(id)!;
      layout.boxes.push({ id, label: truncate(n.label ?? id, LABEL_CHARS), kind: n.kind, status: n.status, x, y });
    });
  });

  for (const n of nodes) {
    const to = xy.get(n.id);
    if (!to) continue;
    for (const dep of n.deps ?? []) {
      const from = xy.get(dep);
      if (!from) continue;
      const x1 = from[0] + BOX_WIDTH;
      const y1 = from[1] + BOX_HEIGHT / 2;
      const x2 = to[0];
      const y2 = to[1] + BOX_HEIGHT / 2;
      const mid = (x1 + x2) / 2;
      layout.edges.push({ from: dep, to: n.id, d: `M${x1} ${y1} C${mid} ${y1} ${mid} ${y2} ${x2} ${y2}` });
    }
  }

  return layout;
}
