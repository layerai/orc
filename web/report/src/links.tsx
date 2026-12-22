import { useData } from "./context";
import { External } from "./external";
import { safeURL } from "./format";
import type { Node, Resource } from "./model";

// Link is one thing a plugin made, named by what it is of: a node by its
// kind, a file of the store as a file.
export interface Link {
  plugin: string;
  label: string;
  resource: Resource;
}

const LABELS: Record<string, string> = {
  asset: "Generation",
  deliverable: "Deliverable",
  entity: "Reference",
  material: "Material",
  copy: "Copy",
};

// linksOf lists what plugins made of a node and of its files.
export function linksOf(n: Node, files: Record<string, { resources?: Record<string, Resource> }> | undefined): Link[] {
  const out: Link[] = [];
  for (const [plugin, resource] of Object.entries(n.resources ?? {})) {
    out.push({ plugin, label: LABELS[n.kind] ?? n.kind, resource });
  }
  const outputs = n.outputs ?? [];
  outputs.forEach((ref, i) => {
    for (const [plugin, resource] of Object.entries(files?.[ref]?.resources ?? {})) {
      out.push({ plugin, label: outputs.length > 1 ? `File ${i + 1}` : "File", resource });
    }
  });
  return out;
}

// Links shows what plugins made of a node, each opening on its service when
// the plugin gave a URL.
export function Links({ n }: { n: Node }) {
  const { report } = useData();
  const links = linksOf(n, report.files);
  if (!links.length) return null;
  return (
    <ul class="plain links">
      {links.map((l) => (
        <li key={l.plugin + l.label + l.resource.id}>
          <span class="muted">{l.plugin}</span> {l.label}:{" "}
          <External url={l.resource.url}>
            <span class="mono">{l.resource.id}</span>
          </External>
          {safeURL(l.resource.url) && <span class="muted"> ↗</span>}
        </li>
      ))}
    </ul>
  );
}

// openURL returns where a person opens a file on its service, if a plugin
// said, else where they open the node.
export function openURL(n: Node, ref: string, files: Record<string, { resources?: Record<string, Resource> }> | undefined): [string, string] | undefined {
  for (const [plugin, r] of Object.entries(files?.[ref]?.resources ?? {})) {
    const url = safeURL(r.url);
    if (url) return [plugin, url];
  }
  for (const [plugin, r] of Object.entries(n.resources ?? {})) {
    const url = safeURL(r.url);
    if (url) return [plugin, url];
  }
  return undefined;
}
