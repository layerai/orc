import { Fragment, type ComponentChildren } from "preact";
import { useData } from "./context";
import { publishing } from "./format";

export function Badge({ status, title }: { status: string; title?: string }) {
  return (
    <span class={`badge s-${status}`} title={title}>
      {status}
    </span>
  );
}

export function PublishBadge({ action }: { action: string }) {
  return (
    <span class={`badge s-${action}`} title={`orc publish: ${action}`}>
      {publishing(action)}
    </span>
  );
}

// NodeLink opens a node in the details panel.
export function NodeLink({ id }: { id: string }) {
  const { select } = useData();
  return (
    <a
      class="link mono"
      href="#"
      onClick={(e) => {
        e.preventDefault();
        select(id);
      }}
    >
      {id}
    </a>
  );
}

export function NodeLinks({ ids }: { ids: string[] }) {
  return (
    <span>
      {ids.map((id, i) => (
        <Fragment key={id}>
          {i > 0 && ", "}
          <NodeLink id={id} />
        </Fragment>
      ))}
    </span>
  );
}

export function Section(props: { id?: string; title: string; count?: ComponentChildren; children: ComponentChildren }) {
  return (
    <section id={props.id}>
      <h2>
        {props.title}
        {props.count !== undefined && <span class="count">{props.count}</span>}
      </h2>
      {props.children}
    </section>
  );
}

export function Empty({ children }: { children: ComponentChildren }) {
  return <p class="empty">{children}</p>;
}
