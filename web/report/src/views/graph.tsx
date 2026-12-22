import { useMemo } from "preact/hooks";
import { useData } from "../context";
import { BOX_HEIGHT, BOX_WIDTH, layoutGraph } from "../layout";
import { Section } from "../ui";

const LEGEND: [string, string][] = [
  ["current", "current"],
  ["new", "new"],
  ["stale", "stale or changed"],
  ["inflight", "in flight or in review"],
  ["input", "input"],
];

// Graph draws every node, inputs on the left, and highlights a selected
// node's lineage.
export function Graph() {
  const { report, lineage, select, selected } = useData();
  const layout = useMemo(() => layoutGraph(report.nodes), [report]);
  const on = useMemo(() => (selected ? lineage.of(selected) : undefined), [lineage, selected]);

  return (
    <Section id="graph" title="Graph" count={`${layout.boxes.length} nodes`}>
      <div class="legend">
        {LEGEND.map(([c, label]) => (
          <span key={c} style={`--c: var(--${c})`}>
            {label}
          </span>
        ))}
        <span class="muted" style="--c: transparent">
          Click a node to see it and what it touches.
        </span>
      </div>
      <div class="graph-wrap">
        <svg
          class="graph"
          width={layout.width}
          height={layout.height}
          viewBox={`0 0 ${layout.width} ${layout.height}`}
          onClick={(e) => {
            if (e.target === e.currentTarget) select(undefined);
          }}
        >
          {layout.edges.map((e) => {
            const hot = on?.has(e.from) && on.has(e.to);
            return <path key={e.from + ">" + e.to} class={"edge" + (on ? (hot ? " hot" : " dim") : "")} d={e.d} />;
          })}
          {layout.boxes.map((b) => (
            <g
              key={b.id}
              class={"node" + (on && !on.has(b.id) ? " dim" : "") + (b.id === selected ? " sel" : "")}
              transform={`translate(${b.x},${b.y})`}
              onClick={() => select(b.id)}
            >
              <title>
                {b.id} ({b.status})
              </title>
              <rect class="body" width={BOX_WIDTH} height={BOX_HEIGHT} rx={5} />
              <rect class={`mark s-${b.status}`} width={5} height={BOX_HEIGHT} rx={2} />
              <text x={13} y={17}>
                {b.label}
              </text>
            </g>
          ))}
        </svg>
      </div>
    </Section>
  );
}
