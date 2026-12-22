import { useMemo, useState } from "preact/hooks";
import { useData } from "../context";
import { Media } from "../media";
import { isOutput } from "../model";
import { Badge, Empty, PublishBadge, Section } from "../ui";

// Library shows every output that has files, as a grid to filter.
export function Library() {
  const { report, select } = useData();
  const [query, setQuery] = useState("");
  const [kind, setKind] = useState("");
  const [status, setStatus] = useState("");

  const outputs = useMemo(() => report.nodes.filter((n) => isOutput(n) && n.outputs?.length), [report]);
  const haystacks = useMemo(
    () =>
      new Map(
        outputs.map((n) => [
          n.id,
          [n.id, n.target ?? "", ...Object.entries(n.axes ?? {}).map(([k, v]) => `${k}=${v}`)].join(" ").toLowerCase(),
        ]),
      ),
    [outputs],
  );

  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const shown = outputs.filter(
    (n) =>
      (!kind || n.kind === kind) &&
      (!status || n.status === status) &&
      terms.every((t) => haystacks.get(n.id)!.includes(t)),
  );

  return (
    <Section id="library" title="Library" count={`${shown.length} of ${outputs.length} outputs with files`}>
      <div class="toolbar">
        <input
          type="search"
          placeholder="Filter by ID, target, locale…"
          aria-label="Filter outputs"
          value={query}
          onInput={(e) => setQuery(e.currentTarget.value)}
        />
        <select aria-label="Kind" value={kind} onChange={(e) => setKind(e.currentTarget.value)}>
          <option value="">Assets and deliverables</option>
          <option value="asset">Assets</option>
          <option value="deliverable">Deliverables</option>
        </select>
        <select aria-label="Status" value={status} onChange={(e) => setStatus(e.currentTarget.value)}>
          <option value="">Any status</option>
          <option value="current">Current</option>
          <option value="stale">Stale</option>
          <option value="in-review">In review</option>
          <option value="retired">Retired</option>
        </select>
      </div>
      {outputs.length === 0 ? (
        <Empty>Nothing is built yet: run orc build.</Empty>
      ) : shown.length === 0 ? (
        <Empty>No output matches.</Empty>
      ) : (
        <div class="gallery">
          {shown.map((n) => (
            <button
              type="button"
              key={n.id}
              class="out"
              onClick={() => select(n.id)}
              onMouseEnter={(e) => e.currentTarget.querySelector("video")?.play().catch(() => {})}
              onMouseLeave={(e) => e.currentTarget.querySelector("video")?.pause()}
            >
              <div class="media">
                <Media fileRef={n.outputs![0]} />
              </div>
              <div class="info">
                <div class="id">{n.id}</div>
                <div class="row">
                  <Badge status={n.status} />
                  {n.publication && <PublishBadge action={n.publication.action} />}
                  {n.outputs!.length > 1 && <span>{n.outputs!.length} files</span>}
                  {n.built_by && <span>{n.built_by}</span>}
                </div>
              </div>
            </button>
          ))}
        </div>
      )}
    </Section>
  );
}
