import { useMemo, useState } from "preact/hooks";
import { useData } from "../context";
import { Lightbox, type Shot } from "../lightbox";
import { Media } from "../media";
import { filesOf, groupOf, type Node } from "../model";
import { counts, facetKeys, matchesPicks, parseQuery, picksFrom, valueOf, type Picks } from "../search";
import { Badge, Empty, PublishBadge, Section } from "../ui";

// The shelves, in the order things are made: what the project starts from,
// then what is built from it.
const SHELVES: [string, string][] = [
  ["entity", "Entities"],
  ["material", "Materials"],
  ["copy", "Copy"],
  ["asset", "Assets"],
  ["deliverable", "Deliverables"],
];
const KINDS = new Set(SHELVES.map(([k]) => k));

const STATUS_ORDER = ["stale", "changed", "new", "in-review", "in-flight", "current", "input", "retired"];

const FACET_TITLES: Record<string, string> = {
  kind: "Kind",
  status: "Status",
  target: "Target",
  plugin: "Plugin",
  model: "Model",
};

// A shelf shows this many cards until asked for all of them, so a project
// of thousands of outputs stays quick to scroll.
const SHELF_LIMIT = 300;

// Library shows the project as a catalog: everything people make and
// review, on shelves by kind, with search, facets and a matrix of one
// declaration's instances.
export function Library() {
  const { report, index, route, go } = useData();
  const params = route.params ?? {};
  const q = params.q ?? "";
  const mode = params.mode === "matrix" ? "matrix" : "grid";

  const scope = useMemo(() => report.nodes.filter((n) => KINDS.has(n.kind)), [report]);
  const keys = useMemo(() => facetKeys(scope), [scope]);
  const universe = useMemo(() => counts(scope, keys, {}), [scope, keys]);
  const picks = picksFrom(params, keys);

  const matched = useMemo(() => index.search(parseQuery(q), scope), [index, q, scope]);
  const shown = matched.filter((n) => matchesPicks(n, picks));
  const facetCounts = counts(matched, keys, picks);

  const set = (changes: Record<string, string | undefined>) => {
    const next: Record<string, string> = { ...params };
    for (const [k, v] of Object.entries(changes)) {
      if (v) next[k] = v;
      else delete next[k];
    }
    go({ ...route, params: next }, true);
  };
  const toggle = (key: string, value: string) => {
    const s = new Set(picks[key] ?? []);
    if (s.has(value)) s.delete(value);
    else s.add(value);
    set({ [key]: [...s].sort().join(",") || undefined });
  };

  const [shot, setShot] = useState<number | undefined>(undefined);
  const shots = useMemo(() => shotsOf(shown), [shown]);
  const open = (id: string, file?: string) => {
    const i = shots.findIndex((s) => s.node.id === id && (!file || s.file === file));
    if (i >= 0) setShot(i);
  };

  return (
    <Section id="library" title="Library" count={`${shown.length} of ${scope.length}`}>
      <div class="toolbar">
        <input
          type="search"
          placeholder="Search, or filter: status:stale locale:de target:reels"
          aria-label="Search the library"
          value={q}
          onInput={(e) => set({ q: e.currentTarget.value || undefined })}
        />
        <div class="switch" role="radiogroup" aria-label="Layout">
          <button type="button" role="radio" aria-checked={mode === "grid"} onClick={() => set({ mode: undefined })}>
            Shelves
          </button>
          <button type="button" role="radio" aria-checked={mode === "matrix"} onClick={() => set({ mode: "matrix" })}>
            Matrix
          </button>
        </div>
        {Object.values(picks).some((s) => s.size) || q ? (
          <button
            type="button"
            class="plain"
            onClick={() => set(Object.fromEntries([["q", undefined], ...keys.map((k) => [k, undefined])]))}
          >
            Clear
          </button>
        ) : null}
      </div>
      <div class="library">
        <Facets keys={keys} universe={universe} counts={facetCounts} picks={picks} toggle={toggle} />
        <div class="shelves">
          {scope.length === 0 ? (
            <Empty>The project declares nothing to show.</Empty>
          ) : mode === "matrix" ? (
            <Matrix shown={shown} group={params.group} setGroup={(g) => set({ group: g })} open={open} />
          ) : shown.length === 0 ? (
            <Empty>Nothing matches.</Empty>
          ) : (
            SHELVES.map(([kind, title]) => {
              const nodes = shown.filter((n) => n.kind === kind);
              if (!nodes.length) return null;
              return kind === "copy" ? (
                <CopyShelf key={kind} title={title} nodes={nodes} />
              ) : (
                <Shelf key={kind} kind={kind} title={title} nodes={nodes} open={open} />
              );
            })
          )}
        </div>
      </div>
      {shot !== undefined && shots[shot] && <Lightbox shots={shots} at={shot} onMove={setShot} onClose={() => setShot(undefined)} />}
    </Section>
  );
}

function shotsOf(nodes: Node[]): Shot[] {
  const out: Shot[] = [];
  for (const [kind] of SHELVES) {
    if (kind === "copy") continue;
    for (const n of nodes) {
      if (n.kind !== kind) continue;
      for (const file of filesOf(n)) out.push({ node: n, file });
    }
  }
  return out;
}

function Facets(props: {
  keys: string[];
  universe: Map<string, Map<string, number>>;
  counts: Map<string, Map<string, number>>;
  picks: Picks;
  toggle: (key: string, value: string) => void;
}) {
  return (
    <aside class="facets" aria-label="Filters">
      {props.keys.map((key) => {
        const m = props.counts.get(key) ?? new Map<string, number>();
        const picked = props.picks[key] ?? new Set<string>();
        const values = [...new Set([...(props.universe.get(key)?.keys() ?? []), ...picked])].sort(
          key === "status" ? (a, b) => STATUS_ORDER.indexOf(a) - STATUS_ORDER.indexOf(b) : (a, b) => a.localeCompare(b),
        );
        if (values.length < 2 && !picked.size) return null;
        return (
          <fieldset key={key}>
            <legend>{FACET_TITLES[key] ?? key}</legend>
            {values.map((v) => (
              <label key={v} class={m.get(v) ? "" : "zero"}>
                <input type="checkbox" checked={picked.has(v)} onChange={() => props.toggle(key, v)} />
                <span>{v}</span>
                <span class="n">{m.get(v) ?? 0}</span>
              </label>
            ))}
          </fieldset>
        );
      })}
    </aside>
  );
}

function Shelf({ kind, title, nodes, open }: { kind: string; title: string; nodes: Node[]; open: (id: string) => void }) {
  const [all, setAll] = useState(false);
  const cards = all ? nodes : nodes.slice(0, SHELF_LIMIT);
  return (
    <div class={`shelf shelf-${kind}`}>
      <h3>
        {title}
        <span class="count">{nodes.length}</span>
      </h3>
      <div class="gallery">
        {cards.map((n) => (
          <Card key={n.id} n={n} open={open} />
        ))}
      </div>
      {cards.length < nodes.length && (
        <button type="button" class="plain more" onClick={() => setAll(true)}>
          Show all {nodes.length}
        </button>
      )}
    </div>
  );
}

function Card({ n, open }: { n: Node; open: (id: string) => void }) {
  const { select, selected } = useData();
  const files = filesOf(n);
  const flagged = n.status === "stale" || n.status === "changed";
  return (
    <div class={"out" + (flagged ? " flagged" : "") + (selected === n.id ? " sel" : "")}>
      <button
        type="button"
        class="media"
        aria-label={`Enlarge ${n.id}`}
        disabled={!files.length}
        onClick={() => open(n.id)}
        onMouseEnter={(e) => e.currentTarget.querySelector("video")?.play().catch(() => {})}
        onMouseLeave={(e) => e.currentTarget.querySelector("video")?.pause()}
      >
        {files.length ? <Media fileRef={files[0]!} /> : <div class="none">{n.status === "new" ? "never built" : "no files"}</div>}
      </button>
      <button type="button" class="info" onClick={() => select(n.id)}>
        <span class="id">{n.id}</span>
        <span class="row">
          <Badge status={n.status} />
          {n.publication && <PublishBadge action={n.publication.action} />}
          {files.length > 1 && <span>{files.length} files</span>}
          {(n.model || n.built_by) && <span>{n.model ?? n.built_by}</span>}
        </span>
      </button>
    </div>
  );
}

// CopyShelf shows each copy declaration as one card, its locales side by
// side.
function CopyShelf({ title, nodes }: { title: string; nodes: Node[] }) {
  const { select } = useData();
  const groups = new Map<string, Node[]>();
  for (const n of nodes) {
    const g = groupOf(n);
    groups.set(g, [...(groups.get(g) ?? []), n]);
  }
  return (
    <div class="shelf shelf-copy">
      <h3>
        {title}
        <span class="count">{nodes.length}</span>
      </h3>
      <div class="copies">
        {[...groups].map(([g, ns]) => (
          <div key={g} class="copy card">
            <div class="mono muted">{g}</div>
            {ns.map((n) => (
              <button type="button" key={n.id} class={"line" + (n.status === "changed" ? " flagged" : "")} onClick={() => select(n.id)}>
                <span class="locale mono">{Object.values(n.axes ?? {}).join(", ") || "all"}</span>
                <span class="text">{n.text}</span>
                {n.status === "changed" && <Badge status="changed" />}
              </button>
            ))}
          </div>
        ))}
      </div>
    </div>
  );
}

// Matrix lays one declaration's instances out as a table: one axis down,
// usually the locale, every combination of the others across. A
// combination the project does not declare is a gap.
function Matrix(props: { shown: Node[]; group?: string; setGroup: (g: string) => void; open: (id: string, file?: string) => void }) {
  const { report, select } = useData();

  const groups = useMemo(() => {
    const m = new Map<string, Node[]>();
    for (const n of report.nodes) {
      if (!KINDS.has(n.kind) || !n.axes || !Object.keys(n.axes).length) continue;
      const g = groupOf(n);
      m.set(g, [...(m.get(g) ?? []), n]);
    }
    // The largest first: the campaign worth reviewing as a table.
    return [...m].filter(([, ns]) => ns.length > 1).sort((a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0]));
  }, [report]);

  if (!groups.length) return <Empty>No declaration has instances across axes.</Empty>;

  const group = groups.find(([g]) => g === props.group) ?? groups[0]!;
  const [name, instances] = group;
  const shown = new Set(props.shown.map((n) => n.id));

  const axisKeys = [...new Set(instances.flatMap((n) => Object.keys(n.axes ?? {})))];
  const down = axisKeys.includes("locale") ? "locale" : axisKeys[0]!;
  const across = axisKeys.filter((k) => k !== down).sort();
  const order = (key: string, values: string[]) => {
    const declared = key === "locale" ? report.project.locales : report.project.axes?.[key];
    return values.sort((a, b) => rank(declared, a) - rank(declared, b) || a.localeCompare(b));
  };
  const rows = order(down, [...new Set(instances.map((n) => n.axes![down]!))]);
  const colOf = (n: Node) => across.map((k) => valueOf(n, k) ?? "").join(" · ");
  const cols = [...new Set(instances.map(colOf))].sort();
  const cell = new Map(instances.map((n) => [n.axes![down] + "\u0000" + colOf(n), n]));

  return (
    <div class="matrix-wrap">
      <div class="toolbar">
        <select aria-label="Declaration" value={name} onChange={(e) => props.setGroup(e.currentTarget.value)}>
          {groups.map(([g, ns]) => (
            <option key={g} value={g}>
              {g} ({ns.length})
            </option>
          ))}
        </select>
        <span class="muted">
          {down} down{across.length ? `, ${across.join(" and ")} across` : ""}
        </span>
      </div>
      <div class="matrix-scroll">
        <table class="matrix">
          <thead>
            <tr>
              <th>{down}</th>
              {cols.map((c) => (
                <th key={c}>{c || name}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r}>
                <th>{r}</th>
                {cols.map((c) => {
                  const n = cell.get(r + "\u0000" + c);
                  if (!n) {
                    return (
                      <td key={c} class="gap" title="The project declares no such instance">
                        not declared
                      </td>
                    );
                  }
                  const files = filesOf(n);
                  const cls = [n.status, shown.has(n.id) ? "" : "dim"].join(" ");
                  return (
                    <td key={c} class={"cell s-cell-" + cls}>
                      <button type="button" class="media" disabled={!files.length} onClick={() => props.open(n.id)} aria-label={`Enlarge ${n.id}`}>
                        {files.length ? <Media fileRef={files[0]!} /> : <div class="none">never built</div>}
                      </button>
                      <button type="button" class="plain" onClick={() => select(n.id)}>
                        <Badge status={n.status} />
                      </button>
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function rank(declared: string[] | undefined, v: string): number {
  const i = declared?.indexOf(v) ?? -1;
  return i < 0 ? Number.MAX_SAFE_INTEGER : i;
}
