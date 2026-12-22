import { useData } from "../context";
import { External } from "../external";
import { day, duration, metric, publishing } from "../format";
import { headline } from "../plan";
import { Badge, Empty, NodeLink, PublishBadge, Section } from "../ui";

export function Overview() {
  const { report } = useData();
  return (
    <>
      {report.plan && (
        <p class="headline">
          {headline(report.plan)}{" "}
          <a class="link" href="#/plan">
            See the plan
          </a>
        </p>
      )}
      <Tiles />
      <LastBuild />
      <Lint />
      <Tests />
      <Publishing />
      <MetricsSection />
    </>
  );
}

function Tiles() {
  const s = useData().report.summary;
  const publish = s.publish ?? {};
  const toPublish = Object.keys(publish)
    .filter((a) => a !== "current")
    .sort()
    .map((a) => `${publish[a]} ${publishing(a)}`)
    .join(", ");
  const waiting =
    [s.in_review && `${s.in_review} in review`, s.in_flight && `${s.in_flight} jobs in flight`].filter(Boolean).join(", ") ||
    "what orc build would do";

  return (
    <section id="summary">
      <div class="tiles">
        <Tile label="Outputs" value={s.outputs} sub={`of ${s.nodes} nodes`} />
        <Tile label="Up to date" value={s.current} tone="current" sub="built from what the project holds" />
        <Tile label="To build" value={`${s.new} new, ${s.stale} stale`} tone={s.new + s.stale ? "stale" : undefined} sub={waiting} />
        <Tile label="Retired" value={s.retired} sub="in the state, gone from the project" />
        <Tile label="Lint" value={`${s.lint_errors} errors`} tone={s.lint_errors ? "error" : undefined} sub={`${s.lint_warnings} warnings`} />
        <Tile
          label="Tests"
          value={`${s.tests_passed} passed, ${s.tests_failed} failed`}
          tone={s.tests_failed ? "error" : undefined}
          sub={`${s.tests_pending} not judged` + (s.tests_skipped ? `, ${s.tests_skipped} stand-ins skipped` : "")}
        />
        <Tile label="Publishing" value={`${publish.current ?? 0} published`} sub={toPublish || "nothing to publish"} />
      </div>
    </section>
  );
}

function Tile(props: { label: string; value: string | number; sub: string; tone?: string }) {
  return (
    <div class="tile">
      <div class="label">{props.label}</div>
      <div class="value" style={props.tone ? `color: var(--${props.tone})` : undefined}>
        {props.value}
      </div>
      <div class="sub">{props.sub}</div>
    </div>
  );
}

function LastBuild() {
  const { report } = useData();
  const b = report.last_build;
  return (
    <Section id="last-build" title="Last build">
      {b ? (
        <div class="card">
          <div>
            <Badge status={b.failed ? "failed" : "complete"} /> Started <b>{b.started_at}</b>, finished <b>{b.finished_at}</b>
            {duration(b.started_at, b.finished_at) && ` (${duration(b.started_at, b.finished_at)})`}. Built{" "}
            {b.built?.length ?? 0}, retired {b.retired?.length ?? 0}.
          </div>
          {b.failed && (
            <p>
              Stopped at <code>{b.failed}</code>: {b.error}
            </p>
          )}
          <IDList title="Built" ids={b.built} />
          <IDList title="Retired" ids={b.retired} plain />
          <IDList title="Approved in review" ids={b.reviewed} />
          <IDList title="Still waiting for review" ids={b.waiting} />
        </div>
      ) : (
        <Empty>
          The state records no build yet
          {report.summary.current > 0 && ", or only builds from a release of orc that did not record them"}.
        </Empty>
      )}
    </Section>
  );
}

function IDList({ title, ids, plain }: { title: string; ids?: string[]; plain?: boolean }) {
  if (!ids?.length) return null;
  return (
    <details>
      <summary>
        {title} {ids.length} outputs
      </summary>
      <ul class="plain mono">
        {ids.map((id) => (
          <li key={id}>{plain ? id : <NodeLink id={id} />}</li>
        ))}
      </ul>
    </details>
  );
}

function Lint() {
  const lint = useData().report.lint ?? [];
  return (
    <Section id="lint" title="Lint" count={`${lint.length} findings`}>
      {lint.length ? (
        <table>
          <thead>
            <tr>
              <th>Severity</th>
              <th>Where</th>
              <th>Finding</th>
            </tr>
          </thead>
          <tbody>
            {lint.map((d, i) => (
              <tr key={i}>
                <td>
                  <Badge status={d.severity} />
                </td>
                <td class="id">
                  {d.file}
                  {d.line ? `:${d.line}` : ""}
                </td>
                <td>{d.message}</td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <Empty>Lint finds nothing.</Empty>
      )}
    </Section>
  );
}

function Tests() {
  const tests = useData().report.tests ?? [];
  return (
    <Section id="tests" title="Tests" count={`${tests.length} cases`}>
      {tests.length ? (
        <table>
          <thead>
            <tr>
              <th>Test</th>
              <th>Output</th>
              <th>Verdict</th>
              <th>Reasons</th>
              <th>Judged</th>
            </tr>
          </thead>
          <tbody>
            {tests.map((c, i) => (
              <tr key={i}>
                <td class="id">{c.test}</td>
                <td class="id">
                  <NodeLink id={c.output} />
                </td>
                <td>
                  {c.status === "cached" || c.status === "judged" ? (
                    <>
                      <Badge status={c.pass ? "passed" : "failed"} />
                      {c.score !== undefined && <span class="muted"> {c.score}</span>}
                    </>
                  ) : (
                    <Badge status={c.status} />
                  )}
                </td>
                <td>{(c.reasons ?? []).join("; ")}</td>
                <td class="muted">
                  {c.judge} {c.ran_at}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <Empty>The project has no tests.</Empty>
      )}
    </Section>
  );
}

function Publishing() {
  const publish = useData().report.publish ?? [];
  return (
    <Section id="publish" title="Publishing" count={`${publish.length} deliverables`}>
      {publish.length ? (
        <table>
          <thead>
            <tr>
              <th>Deliverable</th>
              <th>Next</th>
              <th>Publisher</th>
              <th>Name</th>
              <th>Why, or where</th>
            </tr>
          </thead>
          <tbody>
            {publish.map((r) => (
              <tr key={r.node}>
                <td class="id">
                  <NodeLink id={r.node} />
                </td>
                <td>
                  <PublishBadge action={r.action} />
                </td>
                <td>{r.publisher}</td>
                <td class="mono">{r.name}</td>
                <td>
                  {(r.reasons ?? []).join("; ")}
                  {r.external_id && (
                    <div class="muted mono">
                      <External url={r.url}>{r.external_id}</External> {r.published_at}
                    </div>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <Empty>The project has no deliverables.</Empty>
      )}
    </Section>
  );
}

function MetricsSection() {
  const m = useData().report.metrics;
  if (!m) return null;
  return (
    <Section id="metrics" title="Metrics" count={`${day(m.since)} to ${day(m.until)}`}>
      {m.lines.length ? (
        <table>
          <thead>
            <tr>
              <th>Deliverable</th>
              <th>Name</th>
              <th>Rows</th>
              {m.columns.map((c) => (
                <th key={c}>{c}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {m.lines.map((l) => (
              <tr key={l.node + "@" + l.version}>
                <td class="id">
                  <NodeLink id={l.node} />
                </td>
                <td class="mono">{l.name}</td>
                <td>{l.rows}</td>
                {m.columns.map((c) => (
                  <td key={c} class="mono">
                    {metric(l.metrics, c)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        <Empty>No metrics in this period match a published creative.</Empty>
      )}
      {m.unmatched > 0 && (
        <p class="muted">
          {m.unmatched} of {m.rows} rows name no creative orc published.
        </p>
      )}
    </Section>
  );
}
