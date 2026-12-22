import { useData } from "./context";
import { bytes } from "./format";

// Media shows one file: an image, video or audio player, or its text. A
// thumbnail shows its embedded small copy when it has one; the full view
// shows the file, and falls back to the small copy when the file is not on
// this machine's disk.
export function Media({ fileRef, full }: { fileRef: string; full?: boolean }) {
  const { previews, report } = useData();
  const p = previews[fileRef];
  if (!p) {
    // A report.json read on its own has the files but not their content.
    const f = report.files?.[fileRef];
    if (!f) return <div class="none">not in the state</div>;
    return <div class="none">{(f.media_type || "file") + ", " + bytes(f.size)}</div>;
  }
  if (p.missing) return <div class="none">{(report.files?.[fileRef]?.input ? "not on disk: " : "not in the store: ") + p.missing}</div>;
  if (p.kind === "image" && (p.thumb || p.src)) {
    const src = full ? (p.src ?? p.thumb) : (p.thumb ?? p.src);
    return (
      <img
        src={src}
        alt={fileRef}
        loading="lazy"
        onError={(e) => {
          if (p.thumb && e.currentTarget.src !== p.thumb) e.currentTarget.src = p.thumb;
        }}
      />
    );
  }
  if (p.src && p.kind === "video") {
    return full ? (
      <video src={p.src} preload="metadata" controls playsInline />
    ) : (
      <video src={p.src} preload="metadata" muted loop playsInline />
    );
  }
  if (p.src && p.kind === "audio") return <audio src={p.src} controls preload="none" />;
  if (p.text !== undefined) return <pre>{(p.placeholder ? "placeholder stand-in\n" : "") + p.text}</pre>;
  return <div class="none">{(p.type || "file") + ", " + bytes(p.size) + (p.kind ? ", too large to embed" : "")}</div>;
}
