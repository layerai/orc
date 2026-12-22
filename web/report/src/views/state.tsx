import { useData } from "../context";
import { short } from "../format";
import { Badge, Empty, NodeLink, Section } from "../ui";

// State lists every node and what the state records for it, then the feeds
// and plugins orc.lock pins.
export function State() {
  const { report } = useData();
  const feeds = report.feeds ?? [];
  const plugins = report.plugins ?? [];

  return (
    <>
      <Section id="state" title="State" count="every node and what the state records for it">
        <table>
          <thead>
            <tr>
              <th>Node</th>
              <th>Status</th>
              <th>Hash</th>
              <th>Built</th>
              <th>Outputs</th>
            </tr>
          </thead>
          <tbody>
            {report.nodes.map((n) => (
              <tr key={n.id}>
                <td class="id">
                  <NodeLink id={n.id} />
                </td>
                <td>
                  <Badge status={n.status} />
                  {n.because && <span class="muted"> ({n.because.join(", ")} changed)</span>}
                  {n.job && <span class="muted"> job {n.job}</span>}
                </td>
                <td class="mono muted" title={n.hash}>
                  {short(n.hash)}
                </td>
                <td class="muted">
                  {n.built_at}
                  {n.built_by && ` by ${n.built_by}`}
                </td>
                <td class="mono muted">
                  {(n.outputs ?? []).map((ref) => (
                    <div key={ref} title={ref}>
                      {short(ref)}
                    </div>
                  ))}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Section>

      <Section id="lock" title="Feeds and plugins">
        {feeds.length ? (
          <table>
            <thead>
              <tr>
                <th>Feed</th>
                <th>Source</th>
                <th>On change</th>
                <th>Pinned snapshot</th>
              </tr>
            </thead>
            <tbody>
              {feeds.map((f) => (
                <tr key={f.name}>
                  <td class="id">feed.{f.name}</td>
                  <td class="mono">{f.source}</td>
                  <td>{f.on_change}</td>
                  <td class="mono muted">
                    <span title={f.hash}>{short(f.hash)}</span> {f.fetched_at}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <Empty>The project reads no feeds.</Empty>
        )}
        <div class="gap" />
        {plugins.length ? (
          <table>
            <thead>
              <tr>
                <th>Plugin</th>
                <th>Source</th>
                <th>Version</th>
                <th>Does</th>
                <th>May reach</th>
              </tr>
            </thead>
            <tbody>
              {plugins.map((p) => (
                <tr key={p.name}>
                  <td>{p.name}</td>
                  <td class="mono">{p.source}</td>
                  <td class="mono">{p.version}</td>
                  <td>{(p.types ?? []).join(", ")}</td>
                  <td class="mono">{(p.hosts ?? []).join(", ")}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <Empty>
            The project declares no plugins: everything runs on orc's built-in placeholder, core and local store.
          </Empty>
        )}
      </Section>
    </>
  );
}
