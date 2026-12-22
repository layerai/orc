// The report's model, as internal/report writes it. The Go types are the
// source of truth: change both together.

export type Status =
  | "current"
  | "new"
  | "stale"
  | "in-flight"
  | "in-review"
  | "retired"
  | "input"
  | "changed";

export interface Report {
  format?: number;
  generated_at: string;
  orc_version?: string;
  project: Project;
  summary: Summary;
  nodes: Node[];
  last_build?: Build;
  plan?: Plan;
  saved_plan?: SavedPlan;
  lint?: Diag[];
  tests?: Case[];
  publish?: Release[];
  metrics?: Metrics;
  feeds?: Feed[];
  plugins?: Plugin[];
  files?: Record<string, File>;
}

export interface Project {
  name: string;
  root: string;
  storage: string;
  state: string;
  locales?: string[];
  axes?: Record<string, string[]>;
  judge?: string;
  targets?: string;
}

export interface Summary {
  nodes: number;
  outputs: number;
  current: number;
  new: number;
  stale: number;
  in_flight: number;
  in_review: number;
  retired: number;
  lint_errors: number;
  lint_warnings: number;
  tests_passed: number;
  tests_failed: number;
  tests_pending: number;
  tests_skipped: number;
  publish?: Record<string, number>;
}

export interface Node {
  id: string;
  kind: string;
  name: string;
  axes?: Record<string, string>;
  labels?: Record<string, string>;
  deps?: string[];
  hash?: string;
  file?: string;
  // group is the declaration the node is an instance of: kind.name.
  group?: string;
  status: Status;
  because?: string[];
  recipe?: string;
  prompt?: string;
  plugin?: string;
  model?: string;
  target?: string;
  publisher?: string;
  text?: string;
  text_fields?: Record<string, string>;
  inputs?: string[];
  built_at?: string;
  built_by?: string;
  outputs?: string[];
  job?: string;
  resources?: Record<string, Resource>;
  review_url?: string;
  lint_errors?: string[];
  publication?: Release;
}

export type Action = "create" | "rebuild" | "retire" | "resume" | "changed" | "import" | "review";

export interface Plan {
  summary: { create: number; rebuild: number; retire: number; resume: number; import: number; unchanged: number };
  changes: Change[];
  moves?: { from: string; to: string; records: number; stale?: string[] }[];
  adopted?: { node: string; id: string; publisher: string }[];
}

export interface Change {
  id: string;
  kind: string;
  action: Action;
  hash?: string;
  because?: string[];
  job?: string;
  model?: string;
  import_id?: string;
  reviewed?: boolean;
  waiting?: string;
  // causes are the changes the build starts from that lead to this one; a
  // change that is one of them lists itself.
  causes?: string[];
}

export interface SavedPlan {
  created_at: string;
  orc_version?: string;
  changes: number;
  matches: boolean;
  differs?: string[];
}

export interface File {
  ref: string;
  media_type?: string;
  kind?: string;
  size: number;
  placeholder?: boolean;
  // input marks a project file an input node reads; ref is its path.
  input?: boolean;
  path?: string;
  resources?: Record<string, Resource>;
  missing?: boolean;
  error?: string;
}

// Resource is what a plugin made on its service: its ID there, and where a
// person opens it, when the plugin said.
export interface Resource {
  id: string;
  url?: string;
}

export interface Build {
  started_at: string;
  finished_at: string;
  built?: string[];
  retired?: string[];
  reviewed?: string[];
  waiting?: string[];
  failed?: string;
  error?: string;
}

export interface Diag {
  severity: string;
  file?: string;
  line?: number;
  message: string;
}

export interface Case {
  test: string;
  output: string;
  status: string;
  pass: boolean;
  score?: number;
  reasons?: string[];
  judge?: string;
  ran_at?: string;
}

export interface Release {
  node: string;
  publisher: string;
  action: string;
  reasons?: string[];
  name?: string;
  version?: number;
  external_id?: string;
  url?: string;
  published_at?: string;
}

export interface Feed {
  name: string;
  source: string;
  on_change?: string;
  hash?: string;
  fetched_at?: string;
}

export interface Plugin {
  name: string;
  source: string;
  version: string;
  types?: string[];
  hosts?: string[];
}

export interface Metrics {
  since: string;
  until: string;
  columns: string[];
  lines: MetricsLine[];
  rows: number;
  unmatched: number;
}

export interface MetricsLine {
  node: string;
  name: string;
  version: number;
  rows: number;
  metrics: Record<string, number>;
}

// Preview is how the page shows one output: embedded as a data: URL, linked
// from the local store, or as text.
export interface Preview {
  kind?: string;
  type?: string;
  size: number;
  src?: string;
  // thumb is a small copy of a large image, embedded when src is not.
  thumb?: string;
  text?: string;
  path?: string;
  placeholder?: boolean;
  missing?: string;
}

// Payload is what orc report embeds in the page. A report.json read on its
// own has no previews.
export interface Payload {
  report: Report;
  previews?: Record<string, Preview>;
  // live is set on a page orc report --serve serves: where to ask whether
  // the project changed, and what it answers now.
  live?: { poll: string; version: string };
}

// groupOf returns the declaration a node is an instance of. Reports
// written before group existed have it from the ID.
export function groupOf(n: Node): string {
  if (n.group) return n.group;
  if (n.kind === "target") return "target.*";
  return n.kind + "." + n.name.replace(/\[.*$/, "");
}

// filesOf returns the files that show a node: what its last build made,
// or, for an input, the project files it reads.
export function filesOf(n: Node): string[] {
  return n.outputs?.length ? n.outputs : (n.inputs ?? []);
}

export function isOutput(n: Node): boolean {
  return n.kind === "asset" || n.kind === "deliverable";
}
