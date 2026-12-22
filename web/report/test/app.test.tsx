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

  it("traces the plan to what changed", async () => {
    await show("#/plan");
    expect(root.querySelector(".headline")?.textContent).toBe("7 outputs are out of date because 1 input changed.");
    const cause = root.querySelector(".cause")!;
    expect(cause.querySelector(".head a")?.textContent).toBe("copy.tagline[de]");
    expect(cause.querySelector(".says")?.textContent).toBe("Das Frostfest beginnt");
    // What reads the tagline comes first; what comes only through the
    // voice-over is under it.
    const top = [...cause.querySelectorAll(":scope > ul.tree > li > .change a")].map((a) => a.textContent);
    expect(top[0]).toBe("asset.vo[de]");
    expect(cause.querySelectorAll(".change")).toHaveLength(7);
    const nested = report.plan!.changes.filter((c) => c.action === "rebuild" && !c.because?.includes("copy.tagline[de]"));
    expect(cause.querySelectorAll("ul.tree ul .change")).toHaveLength(nested.length);
  });

  it("says on the overview what a build would do", async () => {
    await show("#/overview");
    expect(root.querySelector(".headline")?.textContent).toContain("7 outputs are out of date");
  });

  it("says whether a saved plan still holds", async () => {
    const saved = { ...report, saved_plan: { created_at: "2026-12-20T00:00:00Z", changes: 8, matches: false, differs: ["asset.vo[de] changed since the plan"] } };
    location.hash = "#/plan";
    await act(() => render(<App payload={{ report: saved }} />, root));
    expect(root.querySelector(".banner.bad")?.textContent).toContain("asset.vo[de] changed since the plan");
  });

  it("draws the graph by declaration, or by instance", async () => {
    const live = report.nodes.filter((n) => n.status !== "retired");
    await show("#/graph");
    const groups = new Set(live.map((n) => n.group));
    expect(root.querySelectorAll("svg.graph g.node")).toHaveLength(groups.size);
    // ua_video's 18 instances are one box, with a bar of where they stand.
    const video = [...root.querySelectorAll("svg.graph g.node")].find((g) => g.querySelector("title")?.textContent?.startsWith("deliverable.ua_video "))!;
    expect(video.querySelector("text")?.textContent).toContain("×18");
    expect(video.querySelectorAll(".bar rect")).toHaveLength(2);

    await act(() => {
      video.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
    await act(() => new Promise((r) => setTimeout(r, 0)));
    expect(root.querySelector("#panel.open .title")?.textContent).toBe("deliverable.ua_video");
    expect(root.querySelectorAll("#panel.open tbody tr")).toHaveLength(18);

    render(null, root);
    await show("#/graph?by=instance");
    expect(root.querySelectorAll("svg.graph g.node")).toHaveLength(live.length);
  });

  it("dims what the plan leaves alone, and slices the graph by an axis", async () => {
    await show("#/graph?by=instance&plan=1");
    const lit = [...root.querySelectorAll("svg.graph g.node:not(.dim)")].map((g) => g.querySelector("title")!.textContent!.split(" ")[0]);
    expect(lit.sort()).toEqual(report.plan!.changes.map((c) => c.id).sort());

    render(null, root);
    await show("#/graph?by=instance&locale=en");
    const shown = [...root.querySelectorAll("svg.graph g.node title")].map((t) => t.textContent!);
    expect(shown.some((t) => t.includes("[de]") || t.includes(",de,"))).toBe(false);
    expect(shown.some((t) => t.startsWith("entity.yeti"))).toBe(true);
  });

  it("shelves the library, and filters it by search and facets", async () => {
    await show("#/library");
    const cards = () => root.querySelectorAll(".gallery .out").length;
    const shelved = report.nodes.filter((n) => ["entity", "material", "asset", "deliverable"].includes(n.kind));
    expect(cards()).toBe(shelved.length);
    expect(root.querySelectorAll(".copies .line")).toHaveLength(report.nodes.filter((n) => n.kind === "copy").length);

    const input = root.querySelector<HTMLInputElement>(".toolbar input")!;
    input.value = "status:stale locale:de target:reels";
    await act(() => {
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(cards()).toBe(2);
    expect(location.hash).toContain("q=status");

    input.value = "";
    await act(() => {
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const facet = (key: string, value: string) => {
      const set = [...root.querySelectorAll(".facets fieldset")].find((f) => f.querySelector("legend")?.textContent?.toLowerCase() === key)!;
      return [...set.querySelectorAll("label")].find((l) => l.querySelector("span")?.textContent === value)!;
    };
    await act(() => facet("status", "stale").querySelector("input")!.click());
    expect(cards()).toBe(report.summary.stale);
    // The locale facet counts only what the status facet lets through.
    expect(facet("locale", "en").querySelector(".n")?.textContent).toBe("0");
    expect(facet("locale", "de").querySelector(".n")?.textContent).toBe(String(report.summary.stale));
  });

  it("lays one declaration out as a matrix", async () => {
    await show("#/library?mode=matrix&group=deliverable.ua_video");
    const rows = root.querySelectorAll("table.matrix tbody tr");
    expect(rows).toHaveLength(report.project.locales!.length);
    expect(rows[0]!.querySelectorAll("td")).toHaveLength(6);
    expect(root.querySelectorAll("table.matrix td.s-cell-stale")).toHaveLength(6);
  });

  it("steps through the library in a lightbox", async () => {
    await show("#/library?kind=asset");
    const enlarge = root.querySelectorAll<HTMLButtonElement>(".gallery .out button.media");
    await act(() => enlarge[0]!.click());
    const box = () => root.querySelector(".lightbox");
    const first = box()?.getAttribute("aria-label");
    expect(first).toBeTruthy();

    await act(() => {
      dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight" }));
    });
    expect(box()?.getAttribute("aria-label")).not.toBe(first);

    await act(() => {
      dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    });
    expect(box()).toBeNull();
  });

  it("finds a node from the header", async () => {
    await show("#/overview");
    const input = root.querySelector<HTMLInputElement>(".finder input")!;
    input.value = "keyart";
    await act(() => {
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const first = root.querySelector(".finder li .mono")?.textContent;
    expect(first).toBe("asset.key_art");

    await act(() => {
      input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    });
    await act(() => new Promise((r) => setTimeout(r, 0)));
    expect(decodeURIComponent(location.hash)).toBe("#/overview?node=asset.key_art");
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

  it("links what plugins made to their services, https only", async () => {
    const ref = report.nodes.find((n) => n.id === "asset.key_art")!.outputs![0]!;
    const linked = {
      ...report,
      nodes: report.nodes.map((n) => (n.id === "asset.key_art" ? { ...n, resources: { svc: { id: "run_1", url: "https://svc.example/runs/1" } } } : n)),
      files: { ...report.files, [ref]: { ...report.files![ref]!, resources: { svc: { id: "file_1", url: "javascript:alert(1)" } } } },
    };
    location.hash = "#/graph?node=asset.key_art";
    await act(() => render(<App payload={{ report: linked }} />, root));
    const links = root.querySelector("#panel .links")!;
    const anchors = [...links.querySelectorAll("a")];
    expect(anchors.map((a) => a.getAttribute("href"))).toEqual(["https://svc.example/runs/1"]);
    expect(anchors[0]!.getAttribute("rel")).toBe("noopener noreferrer");
    expect(links.textContent).toContain("Generation: run_1");
    expect(links.textContent).toContain("File: file_1");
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
