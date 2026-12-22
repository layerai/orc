import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { useData } from "./context";
import { parseQuery } from "./search";
import { Badge } from "./ui";

const LIMIT = 8;

// Finder is the header's search: it jumps to any node from any view. / or
// Ctrl-K focuses it.
export function Finder() {
  const { index, select } = useData();
  const [q, setQ] = useState("");
  const [at, setAt] = useState(0);
  const input = useRef<HTMLInputElement>(null);

  const hits = useMemo(() => (q.trim() ? index.search(parseQuery(q)).slice(0, LIMIT) : []), [index, q]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const typing = e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement || e.target instanceof HTMLSelectElement;
      if ((e.key === "/" && !typing) || (e.key === "k" && (e.metaKey || e.ctrlKey))) {
        e.preventDefault();
        input.current?.focus();
      }
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, []);

  const pick = (id: string) => {
    select(id);
    setQ("");
    input.current?.blur();
  };

  return (
    <div class="finder">
      <input
        ref={input}
        type="search"
        placeholder="Find a node  /"
        aria-label="Find a node"
        aria-controls="finder-hits"
        value={q}
        onInput={(e) => {
          setQ(e.currentTarget.value);
          setAt(0);
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown") setAt((i) => Math.min(i + 1, hits.length - 1));
          else if (e.key === "ArrowUp") setAt((i) => Math.max(i - 1, 0));
          else if (e.key === "Enter" && hits[at]) pick(hits[at].id);
          else if (e.key === "Escape") {
            e.stopPropagation();
            setQ("");
            e.currentTarget.blur();
            return;
          } else return;
          e.preventDefault();
        }}
      />
      {hits.length > 0 && (
        <ul id="finder-hits" role="listbox">
          {hits.map((n, i) => (
            <li key={n.id} role="option" aria-selected={i === at} onMouseDown={(e) => e.preventDefault()} onClick={() => pick(n.id)}>
              <span class="mono">{n.id}</span>
              <Badge status={n.status} />
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
