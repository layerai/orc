import type { ComponentChildren } from "preact";
import { useData } from "./context";
import { External } from "./external";
import { bytes, pairs } from "./format";
import { Links } from "./links";
import { Media } from "./media";
import type { Node } from "./model";
import { Badge, NodeLink, NodeLinks } from "./ui";

// Panel shows one node: what it is, where it stands, what it is built from
// and what is built from it, and its files.
export function Panel() {
  const { byID, groups, lineage, previews, report, selected, select } = useData();
  const n = selected ? byID.get(selected) : undefined;
  const group = !n && selected ? groups.get(selected) : undefined;

  return (
    <aside id="panel" class={n || group ? "open" : ""} aria-hidden={!n && !group} aria-label="Node details">
      {group && <DeclarationPanel id={selected!} instances={group} />}
      {n && (
        <>
          <div class="head">
            <div class="title">{n.id}</div>
            <button type="button" onClick={() => select(undefined)}>
              Close
            </button>
          </div>
          <div class="body">
            <dl>
              <Row k="Status">{n.status + (n.because ? ` (${n.because.join(", ")} changed)` : "")}</Row>
              <Row k="Defined in">{n.file}</Row>
              <Row k="Axes">{pairs(n.axes).join(", ")}</Row>
              <Row k="Labels">{pairs(n.labels).join(", ")}</Row>
              <Row k="Recipe">{n.recipe}</Row>
              <Row k="Plugin">{n.plugin && n.plugin + (n.model ? ` with ${n.model}` : "")}</Row>
              <Row k="Target">{n.target}</Row>
              <Row k="Prompt">{n.prompt}</Row>
              <Row k="Text">{n.text}</Row>
              <Row k="Text fields">{pairs(n.text_fields).join(", ")}</Row>
              <Row k="Reads">{n.inputs?.join(", ")}</Row>
              <Row k="Depends on">{n.deps?.length ? <NodeLinks ids={n.deps} /> : null}</Row>
              <Row k="Used by">{lineage.usedBy(n.id).length ? <NodeLinks ids={lineage.usedBy(n.id)} /> : null}</Row>
              <Row k="On the services">{n.resources || n.outputs?.some((ref) => report.files?.[ref]?.resources) ? <Links n={n} /> : null}</Row>
              <Row k="Hash">{n.hash && <span class="mono">{n.hash}</span>}</Row>
              <Row k="Built">{n.built_at && n.built_at + (n.built_by ? ` by ${n.built_by}` : "")}</Row>
              <Row k="Job in flight">{n.job}</Row>
              <Row k="Review">{n.review_url && <External url={n.review_url}>{n.review_url}</External>}</Row>
              <Row k="Lint">{n.lint_errors?.join("; ")}</Row>
              {n.publication && (
                <>
                  <Row k="Publishing">
                    {`${n.publication.action} with ${n.publication.publisher}` +
                      (n.publication.reasons ? `: ${n.publication.reasons.join("; ")}` : "")}
                  </Row>
                  <Row k="Published">
                    {n.publication.external_id && (
                      <>
                        <External url={n.publication.url}>{n.publication.external_id}</External>{" "}
                        {n.publication.published_at}
                      </>
                    )}
                  </Row>
                </>
              )}
            </dl>

            {n.outputs?.length ? (
              <>
                <h2>{n.status === "current" ? "Files" : "Files of its last build"}</h2>
                <div class="files">
                  {n.outputs.map((ref) => {
                    const p = previews[ref];
                    const f = report.files?.[ref];
                    return (
                      <div key={ref}>
                        <div class="media">
                          <Media fileRef={ref} full />
                        </div>
                        <div class="muted mono caption">
                          {(p?.type ?? f?.media_type ?? "") + ", " + bytes(p?.size ?? f?.size ?? 0)} {ref}
                          {p?.path && (
                            <>
                              {" "}
                              <a class="link" href={p.path}>
                                open from the store
                              </a>
                            </>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              </>
            ) : null}
          </div>
        </>
      )}
    </aside>
  );
}

// DeclarationPanel shows a declaration: its instances, and where each
// stands.
function DeclarationPanel({ id, instances }: { id: string; instances: Node[] }) {
  const { select } = useData();
  const first = instances[0]!;
  return (
    <>
      <div class="head">
        <div class="title">{id}</div>
        <button type="button" onClick={() => select(undefined)}>
          Close
        </button>
      </div>
      <div class="body">
        <dl>
          <Row k="Kind">{first.kind}</Row>
          <Row k="Defined in">{first.file}</Row>
          <Row k="Instances">{String(instances.length)}</Row>
          <Row k="Plugin">{first.plugin && first.plugin + (first.model ? ` with ${first.model}` : "")}</Row>
          <Row k="Recipe">{first.recipe}</Row>
        </dl>
        <table>
          <tbody>
            {instances.map((x) => (
              <tr key={x.id}>
                <td class="id">
                  <NodeLink id={x.id} />
                </td>
                <td>
                  <Badge status={x.status} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

function Row({ k, children }: { k: string; children: ComponentChildren }) {
  if (children === undefined || children === null || children === "" || children === false) return null;
  return (
    <>
      <dt>{k}</dt>
      <dd>{children}</dd>
    </>
  );
}
