import { describe, expect, it, vi } from "vitest";
import { watch } from "../src/live";
import { bytes, duration, metric, publishing, safeURL, short, truncate } from "../src/format";
import { layoutGraph, BOX_WIDTH } from "../src/layout";
import { Lineage } from "../src/lineage";
import type { Report } from "../src/model";
import { formatRoute, parseRoute } from "../src/route";
import { causesOf, headline } from "../src/plan";
import { counts, fuzzy, Index, parseQuery } from "../src/search";
import { themeFromURL } from "../src/theme";
import fixture from "./frostfall.json";

const report = fixture as unknown as Report;

describe("format", () => {
  it("shows sizes, hashes and metrics the way the CLI does", () => {
    expect(bytes(512)).toBe("512 B");
    expect(bytes(1536)).toBe("1.5 KiB");
    expect(short("sha256:0123456789abcdef")).toBe("0123456789ab…");
    expect(truncate("abc", 3)).toBe("abc");
    expect(metric({ a: 12, b: 0.123456 }, "a")).toBe("12");
    expect(metric({ a: 12, b: 0.123456 }, "b")).toBe("0.1235");
    expect(metric({}, "a")).toBe("");
    expect(publishing("publish")).toBe("ready");
    expect(duration("2026-01-01T00:00:00Z", "2026-01-01T00:01:05Z")).toBe("1m 5s");
  });

  it("links only https URLs", () => {
    expect(safeURL("https://example.com/files/1")).toBe("https://example.com/files/1");
    expect(safeURL("javascript:alert(1)")).toBeUndefined();
    expect(safeURL("http://example.com")).toBeUndefined();
    expect(safeURL("not a url")).toBeUndefined();
  });
});

describe("layout", () => {
  const layout = layoutGraph(report.nodes);
  const at = new Map(layout.boxes.map((b) => [b.id, b]));

  it("places every node but the retired ones, each after what it depends on", () => {
    expect(layout.boxes).toHaveLength(report.nodes.filter((n) => n.status !== "retired").length);
    for (const n of report.nodes) {
      for (const d of n.deps ?? []) {
        if (at.has(d) && at.has(n.id)) expect(at.get(d)!.x).toBeLessThan(at.get(n.id)!.x);
      }
    }
  });

  it("draws an edge per dependency and keeps every box inside the drawing", () => {
    const edges = report.nodes.reduce((sum, n) => sum + (n.deps ?? []).filter((d) => at.has(d)).length, 0);
    expect(layout.edges).toHaveLength(edges);
    for (const b of layout.boxes) {
      expect(b.x + BOX_WIDTH).toBeLessThanOrEqual(layout.width);
      expect(b.y).toBeLessThan(layout.height);
    }
  });

  it("never stacks two boxes in one place", () => {
    const places = new Set(layout.boxes.map((b) => `${b.x},${b.y}`));
    expect(places.size).toBe(layout.boxes.length);
  });
});

describe("lineage", () => {
  it("holds a node, what it is built from and what is built from it, and nothing else", () => {
    const lineage = new Lineage(report.nodes);
    const of = lineage.of("asset.vo[de]");
    expect(of.has("copy.tagline[de]")).toBe(true);
    expect([...of].some((id) => id.startsWith("deliverable.ua_video") && id.includes(",de,"))).toBe(true);
    expect(of.has("copy.tagline[en]")).toBe(false);
    expect(of.has("asset.vo[en]")).toBe(false);
  });
});

describe("route", () => {
  it("round-trips a view, a node and the view's filters", () => {
    const r = { view: "library" as const, node: "asset.vo[de]", params: { locale: "de,en", q: "yeti status:stale" } };
    expect(parseRoute(formatRoute(r))).toEqual(r);
    expect(parseRoute("")).toEqual({ view: "overview", node: undefined, params: {} });
    expect(parseRoute("#/graph?theme=dark").params).toEqual({});
    expect(parseRoute("#/nonsense").view).toBe("overview");
  });

  it("reads a theme from the query or the hash", () => {
    expect(themeFromURL({ search: "?theme=dark", hash: "" })).toBe("dark");
    expect(themeFromURL({ search: "", hash: "#/graph?theme=light" })).toBe("light");
    expect(themeFromURL({ search: "?theme=purple", hash: "" })).toBeUndefined();
  });
});

describe("search", () => {
  it("matches letters in order, and ranks substrings and word starts first", () => {
    expect(fuzzy("keyart", "asset.key_art")).toBeGreaterThan(0);
    expect(fuzzy("tra", "asset.key_art")).toBe(-1);
    expect(fuzzy("art", "asset.key_art")).toBeGreaterThan(fuzzy("kyt", "asset.key_art"));
    expect(fuzzy("key", "asset.key_art")).toBeGreaterThan(fuzzy("set", "asset.key_art"));
  });

  it("splits terms from key:value filters", () => {
    expect(parseQuery("  Yeti status:stale locale:DE ")).toEqual({
      terms: ["yeti"],
      filters: [
        ["status", "stale"],
        ["locale", "de"],
      ],
    });
  });

  it("searches IDs, prompts and copy, and filters by fields and axes", () => {
    const index = new Index(report.nodes);
    const ids = (q: string) => index.search(parseQuery(q)).map((n) => n.id);
    expect(ids("frostfest")[0]).toBe("copy.tagline[de]");
    expect(ids("status:stale locale:de target:reels")).toEqual([
      "deliverable.ua_video[meta.reels,de,character]",
      "deliverable.ua_video[meta.reels,de,reward]",
    ]);
    expect(ids("kind:entity")).toEqual(["entity.frostfall", "entity.yeti"]);
  });

  it("counts each facet's values within the other facets' picks", () => {
    const c = counts(report.nodes, ["status", "locale"], { status: new Set(["stale"]) });
    expect(c.get("locale")?.get("de")).toBe(report.summary.stale);
    expect(c.get("locale")?.get("en")).toBeUndefined();
    // A facet's own picks do not narrow its counts.
    expect(c.get("status")?.get("current")).toBe(report.summary.current);
  });
});

describe("plan", () => {
  it("groups rebuilds by root cause, each under what it comes through", () => {
    const plan = {
      summary: { create: 1, rebuild: 3, retire: 0, resume: 0, import: 0, unchanged: 0 },
      changes: [
        { id: "copy.a", kind: "copy", action: "changed" as const, causes: ["copy.a"] },
        { id: "asset.x", kind: "asset", action: "rebuild" as const, because: ["copy.a"], causes: ["copy.a"] },
        { id: "deliverable.y", kind: "deliverable", action: "rebuild" as const, because: ["asset.x"], causes: ["copy.a"] },
        { id: "asset.z", kind: "asset", action: "rebuild" as const, causes: ["asset.z"] },
        { id: "asset.new", kind: "asset", action: "create" as const, causes: ["asset.new"] },
      ],
    };
    const causes = causesOf(plan);
    expect(causes).toHaveLength(1);
    expect(causes[0]!.id).toBe("copy.a");
    expect(causes[0]!.tree.map((b) => b.change.id)).toEqual(["asset.x"]);
    expect(causes[0]!.tree[0]!.children.map((b) => b.change.id)).toEqual(["deliverable.y"]);
    expect(headline(plan)).toBe("3 outputs are out of date because 1 input changed and 1 declaration changed, 1 output is new.");
  });
});

describe("live", () => {
  it("reloads a served page once the project changes", async () => {
    vi.useFakeTimers();
    const answers = ["v1", "v1", "v2"];
    vi.stubGlobal("fetch", async () => new Response(answers.shift() ?? "v2"));
    let reloads = 0;
    watch({ poll: "/version", version: "v1" }, () => reloads++);
    for (let i = 0; i < 4; i++) await vi.advanceTimersByTimeAsync(2000);
    expect(reloads).toBe(1);
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it("never asks from a page read from disk", () => {
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    watch(undefined);
    expect(fetch).not.toHaveBeenCalled();
    vi.unstubAllGlobals();
  });
});
