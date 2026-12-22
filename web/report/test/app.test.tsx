import { render } from "preact";
import { act } from "preact/test-utils";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { App } from "../src/app";
import type { Report } from "../src/model";
import { STORAGE_KEY } from "../src/theme";
import fixture from "./frostfall.json";

const report = fixture as unknown as Report;

let root: HTMLElement;

beforeEach(() => {
  root = document.createElement("div");
  document.body.appendChild(root);
  location.hash = "";
  localStorage.clear();
});

afterEach(() => {
  render(null, root);
  root.remove();
});

async function show(hash: string) {
  location.hash = hash;
  await act(() => render(<App payload={{ report }} />, root));
  await act(() => new Promise((r) => setTimeout(r, 0)));
}

describe("the app", () => {
  it("shows the summary and every section on the overview", async () => {
    await show("#/overview");
    expect(root.querySelector("h1")?.textContent).toBe(report.project.name);
    for (const id of ["summary", "last-build", "lint", "tests", "publish"]) {
      expect(root.querySelector(`section#${id}`), id).not.toBeNull();
    }
    expect(root.querySelector("section#summary")?.textContent).toContain(`${report.summary.stale} stale`);
  });

  it("draws the graph", async () => {
    await show("#/graph");
    expect(root.querySelectorAll("svg.graph g.node")).toHaveLength(report.nodes.filter((n) => n.status !== "retired").length);
  });

  it("filters the library", async () => {
    await show("#/library");
    const cards = () => root.querySelectorAll(".gallery .out").length;
    const all = cards();
    expect(all).toBe(report.nodes.filter((n) => (n.kind === "asset" || n.kind === "deliverable") && n.outputs?.length).length);

    const input = root.querySelector<HTMLInputElement>(".toolbar input")!;
    input.value = "vo de";
    await act(() => {
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(cards()).toBe(1);
  });

  it("lists every node in the state", async () => {
    await show("#/state");
    expect(root.querySelectorAll("section#state tbody tr")).toHaveLength(report.nodes.length);
  });

  it("opens a node from the URL, and closes it", async () => {
    await show("#/graph?node=" + encodeURIComponent("asset.vo[de]"));
    const panel = root.querySelector("#panel")!;
    expect(panel.classList.contains("open")).toBe(true);
    expect(panel.textContent).toContain("copy.tagline[de] changed");

    await act(() => (panel.querySelector(".head button") as HTMLButtonElement).click());
    await act(() => new Promise((r) => setTimeout(r, 0)));
    expect(location.hash).toBe("#/graph");
  });

  it("keeps a theme the reader picks, and forgets it for System", async () => {
    await show("#/overview");
    const pick = (label: string) =>
      act(() => [...root.querySelectorAll<HTMLButtonElement>(".switch button")].find((b) => b.textContent === label)!.click());

    await pick("Dark");
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(localStorage.getItem(STORAGE_KEY)).toBe("dark");

    await pick("System");
    expect(localStorage.getItem(STORAGE_KEY)).toBeNull();
  });
});
