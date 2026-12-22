import { createContext } from "preact";
import { useContext } from "preact/hooks";
import type { Node, Preview, Report } from "./model";
import { Lineage } from "./lineage";

export interface Data {
  report: Report;
  previews: Record<string, Preview>;
  byID: Map<string, Node>;
  lineage: Lineage;
  // select opens a node in the details panel, or closes it.
  select: (id: string | undefined) => void;
  selected?: string;
}

export function makeData(report: Report, previews: Record<string, Preview>) {
  return {
    report,
    previews,
    byID: new Map(report.nodes.map((n) => [n.id, n])),
    lineage: new Lineage(report.nodes),
  };
}

export const DataContext = createContext<Data | null>(null);

export function useData(): Data {
  const d = useContext(DataContext);
  if (!d) throw new Error("no report data");
  return d;
}
