import { createContext } from "preact";
import { useContext } from "preact/hooks";
import type { Node, Preview, Report } from "./model";
import { groupsOf } from "./decl";
import { Lineage } from "./lineage";
import type { Route } from "./route";
import { Index } from "./search";

export interface Data {
  report: Report;
  previews: Record<string, Preview>;
  byID: Map<string, Node>;
  // groups are the declarations, kind.name, with their instances.
  groups: Map<string, Node[]>;
  lineage: Lineage;
  index: Index;
  route: Route;
  // go changes the route; replace changes it in place, without a step in
  // the browser's history, for filters that change as a person types.
  go: (r: Route, replace?: boolean) => void;
  // select opens a node in the details panel, or closes it.
  select: (id: string | undefined) => void;
  selected?: string;
}

export function makeData(report: Report, previews: Record<string, Preview>) {
  return {
    report,
    previews,
    byID: new Map(report.nodes.map((n) => [n.id, n])),
    groups: groupsOf(report.nodes),
    lineage: new Lineage(report.nodes),
    index: new Index(report.nodes),
  };
}

export const DataContext = createContext<Data | null>(null);

export function useData(): Data {
  const d = useContext(DataContext);
  if (!d) throw new Error("no report data");
  return d;
}
