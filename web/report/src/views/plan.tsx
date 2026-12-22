import { useData } from "../context";
import { Media } from "../media";
import { filesOf, type Change } from "../model";
import { causesOf, headline, type Branch } from "../plan";
import { Badge, Empty, NodeLink, NodeLinks, PublishBadge, Section } from "../ui";

// Plan shows what orc build, then orc test, then orc publish would do, with
// every rebuild under the change it comes from.
export function PlanView() {
  const { report } = useData();
  const plan = report.plan;
  if (!plan) {
    return (
      <Section id="plan" title="Plan">
        <Empty>This report was written by an orc that did not plan; run orc report again.</Empty>
      </Section>
    );
  }

  const by = (action: string) => plan.changes.filter((c) => c.action === action);
  const causes = causesOf(plan);
  const own = by("rebuild").filter((c) => c.causes?.length === 1 && c.causes[0] === c.id);
  const s = plan.summary;
  const reviews = by("review");

  return (
    <>
      <section id="plan">
        <p class="headline">{headline(plan)}</p>
        <SavedBanner />
        <div class="counts">
          {(
            [
              ["create", s.create],
              ["rebuild", s.rebuild],
              ["resume", s.resume],
              ["review", reviews.length],
              ["import", s.import],
              ["retire", s.retire],
              ["unchanged", s.unchanged],
            ] as [string, number][]
          ).map(([action, n]) => (
            <div key={action} class={"count-tile" + (n ? "" : " zero")}>
              <div class="value">{n}</div>
              <div class="label">{action}</div>
            </div>
          ))}
        </div>
      </section>

      {causes.length > 0 && (
        <Section id="causes" title="Why" count={`${causes.length} ${causes.length === 1 ? "change leads" : "changes lead"} to ${s.rebuild} rebuilds`}>
          <div class="causes">
            {causes.map((c) => (
              <div key={c.id} class="cause card">
                <CauseHead id={c.id} change={c.change} />
                <ul class="tree">
                  {c.tree.map((b) => (
                    <BranchRow key={b.change.id} b={b} />
                  ))}
                </ul>
              </div>
            ))}
          </div>
        </Section>
      )}

      <ChangeList id="own" title="Changed themselves" note="Their own declaration changed, or what they are made with." changes={own} />
      <ChangeList id="create" title="Built for the first time" changes={by("create")} />
      <ChangeList id="resume" title="Jobs to collect" note="An earlier build submitted them." changes={by("resume")} />
      <ChangeList id="review" title="To review" note="Built; a person approves them before anything is built from them." changes={reviews} />
      <ChangeList id="import" title="Imported" note="Adopted from their service instead of built." changes={by("import")} />
      <ChangeList id="retire" title="Retired" note="Gone from the project; the build drops them from the state." changes={by("retire")} />

      {plan.moves?.length ? (
        <Section id="moves" title="State moves">
          <table>
            <thead>
              <tr>
                <th>From</th>
                <th>To</th>
                <th>Records</th>
                <th>Out of date after</th>
              </tr>
            </thead>
            <tbody>
              {plan.moves.map((m) => (
                <tr key={m.from}>
                  <td class="id">{m.from}</td>
                  <td class="id">{m.to}</td>
                  <td>{m.records}</td>
                  <td>{m.stale?.length ? <NodeLinks ids={m.stale} /> : ""}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Section>
      ) : null}
      {plan.adopted?.length ? (
        <Section id="adopted" title="Adopted publications">
          <ul class="plain">
            {plan.adopted.map((a) => (
              <li key={a.node}>
                <NodeLink id={a.node} /> adopts <code>{a.id}</code> from {a.publisher}
              </li>
            ))}
          </ul>
        </Section>
      ) : null}

      <ThenTest />
      <ThenPublish />
    </>
  );
}

function SavedBanner() {
  const sp = useData().report.saved_plan;
  if (!sp) return null;
  return (
    <div class={"banner " + (sp.matches ? "ok" : "bad")}>
      {sp.matches ? (
        <>
          The saved plan from {sp.created_at} still holds: <code>orc build --plan</code> would build exactly these {sp.changes}{" "}
          changes.
        </>
      ) : (
        <>
          The saved plan from {sp.created_at} is out of date; <code>orc build --plan</code> would refuse it. Since then:
          <ul class="plain">
            {sp.differs?.map((d) => (
              <li key={d}>{d}</li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

function CauseHead({ id, change }: { id: string; change?: Change }) {
  const { byID } = useData();
  const n = byID.get(id);
  const what = change?.action === "changed" ? "changed" : change?.action === "create" ? "new" : change ? "changed itself" : "made again";
  const inputs = n?.inputs ?? [];
  return (
    <div class="head">
      <div class="row">
        <NodeLink id={id} />
        <Badge status={change?.action === "create" ? "new" : "changed"} title={what} />
        {n?.file && <span class="muted mono">{n.file}</span>}
      </div>
      {n?.text && <div class="says">{n.text}</div>}
      {n?.prompt && <div class="says muted">{n.prompt}</div>}
      {inputs.length > 0 && (
        <div class="thumbs">
          {inputs.slice(0, 6).map((f) => (
            <div key={f} class="media" title={f}>
              <Media fileRef={f} />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function BranchRow({ b }: { b: Branch }) {
  return (
    <li>
      <ChangeRow c={b.change} />
      {b.children.length > 0 && (
        <ul>
          {b.children.map((x) => (
            <BranchRow key={x.change.id} b={x} />
          ))}
        </ul>
      )}
    </li>
  );
}

// ChangeRow shows a change with the thumbnail of what it last built, which
// the build replaces.
function ChangeRow({ c }: { c: Change }) {
  const { byID } = useData();
  const n = byID.get(c.id);
  const files = n ? filesOf(n) : [];
  return (
    <div class="change">
      <div class="media thumb">{files.length ? <Media fileRef={files[0]!} /> : null}</div>
      <NodeLink id={c.id} />
      <Badge status={c.action} />
      {c.model && <span class="muted">{c.model}</span>}
      {c.waiting && (
        <span class="muted">
          waits on <code>{c.job}</code>
        </span>
      )}
    </div>
  );
}

function ChangeList(props: { id: string; title: string; note?: string; changes: Change[] }) {
  if (!props.changes.length) return null;
  return (
    <Section id={props.id} title={props.title} count={props.changes.length}>
      {props.note && <p class="muted note">{props.note}</p>}
      <div class="changes">
        {props.changes.map((c) => (
          <ChangeRow key={c.id} c={c} />
        ))}
      </div>
    </Section>
  );
}

function ThenTest() {
  const tests = (useData().report.tests ?? []).filter((t) => t.status === "pending" || t.status === "judge");
  if (!tests.length) return null;
  return (
    <Section id="then-test" title="Then orc test judges" count={tests.length}>
      <ul class="plain">
        {tests.map((t) => (
          <li key={t.test + t.output}>
            <code>{t.test}</code> on <NodeLink id={t.output} />
          </li>
        ))}
      </ul>
    </Section>
  );
}

function ThenPublish() {
  const rels = (useData().report.publish ?? []).filter((r) => r.action !== "current");
  if (!rels.length) return null;
  return (
    <Section id="then-publish" title="Then orc publish" count={rels.length}>
      <table>
        <thead>
          <tr>
            <th>Deliverable</th>
            <th>Does</th>
            <th>Why</th>
          </tr>
        </thead>
        <tbody>
          {rels.map((r) => (
            <tr key={r.node}>
              <td class="id">
                <NodeLink id={r.node} />
              </td>
              <td>
                <PublishBadge action={r.action} /> {r.publisher}
                {r.name && <span class="muted mono"> {r.name}</span>}
              </td>
              <td>{r.reasons?.join("; ")}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Section>
  );
}
