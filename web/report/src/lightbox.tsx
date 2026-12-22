import { useEffect } from "preact/hooks";
import { useData } from "./context";
import { openURL } from "./links";
import { Media } from "./media";
import type { Node } from "./model";
import { Badge } from "./ui";

export interface Shot {
  node: Node;
  file: string;
}

// Lightbox shows one file large, and steps through the others with the
// arrow keys. Escape closes it before it closes the details panel.
export function Lightbox(props: { shots: Shot[]; at: number; onMove: (i: number) => void; onClose: () => void }) {
  const { select, report } = useData();
  const { shots, at, onMove, onClose } = props;
  const shot = shots[at]!;
  const open = openURL(shot.node, shot.file, report.files);
  const step = (d: number) => onMove((at + d + shots.length) % shots.length);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const keys: Record<string, () => void> = { Escape: onClose, ArrowRight: () => step(1), ArrowLeft: () => step(-1) };
      const f = keys[e.key];
      if (!f) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      f();
    };
    addEventListener("keydown", onKey, { capture: true });
    return () => removeEventListener("keydown", onKey, { capture: true });
  });

  return (
    <div class="lightbox" role="dialog" aria-modal="true" aria-label={shot.node.id} onClick={(e) => e.target === e.currentTarget && onClose()}>
      <div class="frame">
        <div class="media">
          <Media key={shot.file} fileRef={shot.file} full />
        </div>
        <div class="bar">
          <button type="button" onClick={() => step(-1)} aria-label="Previous">
            ←
          </button>
          <span class="mono">{shot.node.id}</span>
          <Badge status={shot.node.status} />
          <span class="muted">
            {at + 1} of {shots.length}
          </span>
          <span class="grow" />
          {open && (
            <a class="link" href={open[1]} target="_blank" rel="noopener noreferrer">
              Open in {open[0]}
            </a>
          )}
          <button
            type="button"
            onClick={() => {
              onClose();
              select(shot.node.id);
            }}
          >
            Details
          </button>
          <button type="button" onClick={onClose}>
            Close
          </button>
          <button type="button" onClick={() => step(1)} aria-label="Next">
            →
          </button>
        </div>
      </div>
    </div>
  );
}
