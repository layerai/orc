import { render } from "preact";
import { App } from "./app";
import { watch } from "./live";
import type { Payload } from "./model";
import "./app.css";

// The page orc report writes holds the report as JSON in
// <script id="orc-report">. In development, the page has none and the app
// reads report.dev.json instead (see README.md).
async function load(): Promise<Payload> {
  const el = document.getElementById("orc-report");
  if (el?.textContent) return JSON.parse(el.textContent) as Payload;
  if (import.meta.env.DEV) {
    const res = await fetch("/report.dev.json");
    const data = await res.json();
    return "report" in data ? data : { report: data };
  }
  throw new Error("this page holds no report");
}

const root = document.getElementById("app")!;
load().then(
  (payload) => {
    render(<App payload={payload} />, root);
    watch(payload.live);
  },
  (err: unknown) => {
    root.textContent = `The report could not be shown: ${err instanceof Error ? err.message : String(err)}`;
  },
);
