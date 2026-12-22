import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { useData } from "../context";
import { declarations, slice, type Decl } from "../decl";
import { BOX_HEIGHT, BOX_WIDTH, layoutGraph, type Layout } from "../layout";
import { Lineage } from "../lineage";
import { Section } from "../ui";

const LEGEND: [string, string][] = [
  ["current", "current"],
  ["new", "new"],
  ["stale", "stale or changed"],
  ["inflight", "in flight or in review"],
  ["input", "input"],
];

// MINIMAP_OVER is how many boxes a graph has before it gets a minimap.
const MINIMAP_OVER = 200;

interface View {
  x: number;
  y: number;
  k: number;
}

// Graph draws the project left to right, inputs first: one box per
// declaration, or per instance. Selecting a box lights up what it is made
// from and what it feeds; the plan overlay dims what a build leaves alone;
// an axis filter shows one slice.
export function Graph() {
  const { report, lineage, select, selected, route, go } = useData();
  const params = route.params ?? {};
  const byInstance = params.by === "instance";
  const touchedOnly = params.plan === "1";
  const axes = useMemo(() => axesOf(report.project), [report]);
  const picks = Object.fromEntries(axes.map(([k]) => [k, params[k] ?? ""]));

  const set = (changes: Record<string, string | undefined>) => {
    const next: Record<string, string> = { ...params };
    for (const [k, v] of Object.entries(changes)) {
      if (v) next[k] = v;
      else delete next[k];
    }
    go({ ...route, params: next }, true);
  };

  const nodes = useMemo(() => slice(report.nodes, picks), [report, JSON.stringify(picks)]);
  const decls = useMemo(() => declarations(nodes), [nodes]);
  const declByID = useMemo(() => new Map(decls.map((d) => [d.id, d])), [decls]);
  const items = byInstance ? nodes : decls;
  const layout = useMemo(() => layoutGraph(items), [items]);
  const declLineage = useMemo(() => new Lineage(decls), [decls]);

  // The plan touches a node it changes; a declaration, when it touches any
  // of its instances.
  const changed = useMemo(() => new Set(report.plan?.changes.map((c) => c.id) ?? []), [report]);
  const touched = (id: string) =>
    byInstance ? changed.has(id) : (declByID.get(id)?.instances.some((n) => changed.has(n.id)) ?? false);

  // A selected instance lights up its declaration's lineage when the graph
  // shows declarations, and the other way around.
  const focus = byInstance ? selected : selected && (declByID.has(selected) ? selected : groupOfSelected(decls, selected));
  const on = useMemo(() => {
    if (!focus) return undefined;
    if (byInstance) return declByID.has(focus) ? new Set(declByID.get(focus)!.instances.flatMap((n) => [...lineage.of(n.id)])) : lineage.of(focus);
    return declLineage.of(focus);
  }, [focus, byInstance, lineage, declLineage, declByID]);
  const dim = (id: string) => (on ? !on.has(id) : false) || (touchedOnly && !touched(id));

  return (
    <Section id="graph" title="Graph" count={`${layout.boxes.length} ${byInstance ? "nodes" : "declarations"}`}>
      <div class="toolbar">
        <div class="switch" role="radiogroup" aria-label="Show">
          <button type="button" role="radio" aria-checked={!byInstance} onClick={() => set({ by: undefined })}>
            Declarations
          </button>
          <button type="button" role="radio" aria-checked={byInstance} onClick={() => set({ by: "instance" })}>
            Instances
          </button>
        </div>
        <label class="check">
          <input type="checkbox" checked={touchedOnly} onChange={() => set({ plan: touchedOnly ? undefined : "1" })} />
          Only what the plan touches
        </label>
        {axes.map(([k, values]) => (
          <select key={k} aria-label={k} value={picks[k]} onChange={(e) => set({ [k]: e.currentTarget.value || undefined })}>
            <option value="">Every {k}</option>
            {values.map((v) => (
              <option key={v} value={v}>
                {k}={v}
              </option>
            ))}
          </select>
        ))}
      </div>
      <div class="legend">
        {LEGEND.map(([c, label]) => (
          <span key={c} style={`--c: var(--${c})`}>
            {label}
          </span>
        ))}
        <span class="muted" style="--c: transparent">
          Click a box to see it and what it touches. Drag to pan, scroll with Ctrl or pinch to zoom.
        </span>
      </div>
      <Canvas layout={layout} onBackground={() => select(undefined)}>
        {layout.edges.map((e) => {
          const hot = on?.has(e.from) && on.has(e.to);
          const off = dim(e.from) || dim(e.to);
          return <path key={e.from + ">" + e.to} class={"edge" + (hot && !off ? " hot" : off ? " dim" : "")} d={e.d} />;
        })}
        {layout.boxes.map((b) => {
          const d = declByID.get(b.id);
          return (
            <g
              key={b.id}
              class={"node" + (dim(b.id) ? " dim" : "") + (b.id === selected || b.id === focus ? " sel" : "")}
              transform={`translate(${b.x},${b.y})`}
              onClick={(e) => {
                e.stopPropagation();
                select(b.id);
              }}
            >
              <title>
                {b.id} ({b.status})
              </title>
              <rect class="body" width={BOX_WIDTH} height={BOX_HEIGHT} rx={5} />
              <rect class={`mark s-${b.status}`} width={5} height={BOX_HEIGHT} rx={2} />
              <text x={13} y={17}>
                {b.label}
              </text>
              {!byInstance && d && d.instances.length > 1 && <StatusBar d={d} />}
            </g>
          );
        })}
      </Canvas>
    </Section>
  );
}

function groupOfSelected(decls: Decl[], id: string | undefined): string | undefined {
  if (!id) return undefined;
  return decls.find((d) => d.instances.some((n) => n.id === id))?.id;
}

// StatusBar shows how a declaration's instances stand, along its bottom.
function StatusBar({ d }: { d: Decl }) {
  const total = d.instances.length;
  let x = 6;
  const width = BOX_WIDTH - 10;
  return (
    <g class="bar">
      {d.statuses.map(([s, n]) => {
        const w = (n / total) * width;
        const r = <rect key={s} class={`mark s-${s}`} x={x} y={BOX_HEIGHT - 4} width={w} height={3} />;
        x += w;
        return r;
      })}
    </g>
  );
}

function axesOf(p: { locales?: string[]; axes?: Record<string, string[]> }): [string, string[]][] {
  const out: [string, string[]][] = [];
  if (p.locales?.length) out.push(["locale", p.locales]);
  for (const [k, v] of Object.entries(p.axes ?? {})) out.push([k, v]);
  return out;
}

// Canvas pans and zooms its drawing: drag to pan, wheel with Ctrl (or a
// pinch) to zoom around the pointer, and buttons to zoom and to fit. A large
// graph gets a minimap.
function Canvas(props: { layout: Layout; onBackground: () => void; children: preact.ComponentChildren }) {
  const { layout } = props;
  const wrap = useRef<HTMLDivElement>(null);
  const [view, setView] = useState<View>({ x: 0, y: 0, k: 1 });
  const drag = useRef<{ x: number; y: number; vx: number; vy: number; moved: boolean } | null>(null);

  const fit = () => {
    const el = wrap.current;
    if (!el || !el.clientWidth || !el.clientHeight) return setView({ x: 0, y: 0, k: 1 });
    const k = Math.min(1, el.clientWidth / layout.width, el.clientHeight / layout.height);
    setView({ x: (el.clientWidth - layout.width * k) / 2, y: (el.clientHeight - layout.height * k) / 2, k });
  };
  useEffect(fit, [layout]);

  const zoom = (factor: number, cx?: number, cy?: number) => {
    const el = wrap.current;
    const px = cx ?? (el?.clientWidth ?? 0) / 2;
    const py = cy ?? (el?.clientHeight ?? 0) / 2;
    setView((v) => {
      const k = Math.min(4, Math.max(0.1, v.k * factor));
      return { k, x: px - ((px - v.x) * k) / v.k, y: py - ((py - v.y) * k) / v.k };
    });
  };

  useEffect(() => {
    const el = wrap.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (!e.ctrlKey && !e.metaKey) {
        e.preventDefault();
        setView((v) => ({ ...v, x: v.x - e.deltaX, y: v.y - e.deltaY }));
        return;
      }
      e.preventDefault();
      const r = el.getBoundingClientRect();
      zoom(Math.exp(-e.deltaY / 200), e.clientX - r.left, e.clientY - r.top);
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, []);

  // The canvas is as tall as the drawing, up to most of the window, so a
  // small graph does not sit in a tall empty box.
  const height = `min(74vh, ${Math.max(240, layout.height + 48)}px)`;

  return (
    <div class="graph-wrap" ref={wrap} style={{ height }}>
      <svg
        class="graph"
        width="100%"
        height="100%"
        onPointerDown={(e) => {
          drag.current = { x: e.clientX, y: e.clientY, vx: view.x, vy: view.y, moved: false };
        }}
        onPointerMove={(e) => {
          const d = drag.current;
          if (!d || !(e.buttons & 1)) return;
          const dx = e.clientX - d.x;
          const dy = e.clientY - d.y;
          if (!d.moved && Math.abs(dx) + Math.abs(dy) < 4) return;
          if (!d.moved) e.currentTarget.setPointerCapture(e.pointerId);
          d.moved = true;
          setView((v) => ({ ...v, x: d.vx + dx, y: d.vy + dy }));
        }}
        onPointerUp={() => {
          setTimeout(() => (drag.current = null), 0);
        }}
        onClickCapture={(e) => {
          // The end of a drag is not a click on what it ends over.
          if (drag.current?.moved) e.stopPropagation();
        }}
        onClick={(e) => {
          if (!drag.current?.moved && (e.target === e.currentTarget || (e.target as Element).classList.contains("bg"))) props.onBackground();
        }}
      >
        <rect class="bg" width="100%" height="100%" fill="transparent" />
        <g transform={`translate(${view.x},${view.y}) scale(${view.k})`}>{props.children}</g>
      </svg>
      <div class="zoom">
        <button type="button" aria-label="Zoom in" onClick={() => zoom(1.25)}>
          +
        </button>
        <button type="button" aria-label="Zoom out" onClick={() => zoom(0.8)}>
          −
        </button>
        <button type="button" onClick={fit}>
          Fit
        </button>
      </div>
      {layout.boxes.length > MINIMAP_OVER && <Minimap layout={layout} view={view} wrap={wrap.current} />}
    </div>
  );
}

function Minimap({ layout, view, wrap }: { layout: Layout; view: View; wrap: HTMLDivElement | null }) {
  const w = 180;
  const s = w / layout.width;
  const h = Math.max(40, layout.height * s);
  const vw = (wrap?.clientWidth ?? 0) / view.k;
  const vh = (wrap?.clientHeight ?? 0) / view.k;
  return (
    <svg class="minimap" width={w} height={h} viewBox={`0 0 ${layout.width} ${layout.height}`} aria-hidden="true">
      {layout.boxes.map((b) => (
        <rect key={b.id} class={`mark s-${b.status}`} x={b.x} y={b.y} width={BOX_WIDTH} height={BOX_HEIGHT} />
      ))}
      <rect class="viewport" x={-view.x / view.k} y={-view.y / view.k} width={vw} height={vh} />
    </svg>
  );
}
