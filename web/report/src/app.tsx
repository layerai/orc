import { useEffect, useMemo, useState } from "preact/hooks";
import { DataContext, makeData } from "./context";
import { Finder } from "./finder";
import { when } from "./format";
import type { Payload } from "./model";
import { Panel } from "./panel";
import { formatRoute, parseRoute, VIEWS, type Route, type View } from "./route";
import { applyTheme, saveTheme, storedTheme, themeFromURL, watchSystem, type Theme } from "./theme";
import { Graph } from "./views/graph";
import { Library } from "./views/library";
import { Overview } from "./views/overview";
import { PlanView } from "./views/plan";
import { State } from "./views/state";

const TITLES: Record<View, string> = {
  overview: "Overview",
  plan: "Plan",
  graph: "Graph",
  library: "Library",
  state: "State",
};

export function App({ payload }: { payload: Payload }) {
  const base = useMemo(() => makeData(payload.report, payload.previews ?? {}), [payload]);
  const [route, setRoute] = useState<Route>(() => parseRoute(location.hash));
  const [theme, setTheme] = useState<Theme>(() => themeFromURL(location) ?? storedTheme());

  useEffect(() => {
    const onHash = () => setRoute(parseRoute(location.hash));
    addEventListener("hashchange", onHash);
    return () => removeEventListener("hashchange", onHash);
  }, []);

  useEffect(() => {
    applyTheme(theme);
    return theme === "system" ? watchSystem(() => applyTheme("system")) : undefined;
  }, [theme]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && route.node) go({ ...route, node: undefined });
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, [route]);

  // go changes the route through the hash, so the browser's back button
  // walks back through views and selections. Filters change it in place.
  const go = (r: Route, replace?: boolean) => {
    if (replace) {
      history.replaceState(history.state, "", formatRoute(r));
      setRoute(r);
    } else {
      location.hash = formatRoute(r);
    }
  };

  const data = { ...base, route, go, selected: route.node, select: (id: string | undefined) => go({ ...route, node: id }) };
  const r = payload.report;
  const p = r.project;

  return (
    <DataContext.Provider value={data}>
      <header>
        <div class="top">
          <h1>{p.name}</h1>
          <Finder />
          <ThemeSwitch
            theme={theme}
            onChange={(t) => {
              saveTheme(t);
              setTheme(t);
            }}
          />
        </div>
        <div class="meta">
          <span>
            Generated <b>{when(r.generated_at)}</b>
            {r.orc_version && (
              <>
                {" "}
                by orc <b>{r.orc_version}</b>
              </>
            )}
          </span>
          <span>
            Storage <b>{p.storage}</b>
          </span>
          <span>
            State <b>{p.state}</b>
          </span>
          {p.targets && (
            <span>
              Targets <b>{p.targets}</b>
            </span>
          )}
          {p.judge && (
            <span>
              Judge <b>{p.judge}</b>
            </span>
          )}
          {p.locales?.length ? (
            <span>
              Locales <b>{p.locales.join(", ")}</b>
            </span>
          ) : null}
        </div>
      </header>
      <nav aria-label="Views">
        {VIEWS.map((v) => (
          <a key={v} href={formatRoute({ view: v, node: route.node })} aria-current={v === route.view ? "page" : undefined}>
            {TITLES[v]}
          </a>
        ))}
      </nav>
      <main>
        {route.view === "overview" && <Overview />}
        {route.view === "plan" && <PlanView />}
        {route.view === "graph" && <Graph />}
        {route.view === "library" && <Library />}
        {route.view === "state" && <State />}
      </main>
      <Panel />
    </DataContext.Provider>
  );
}

const THEMES: [Theme, string][] = [
  ["system", "System"],
  ["light", "Light"],
  ["dark", "Dark"],
];

function ThemeSwitch({ theme, onChange }: { theme: Theme; onChange: (t: Theme) => void }) {
  return (
    <div class="switch" role="radiogroup" aria-label="Theme">
      {THEMES.map(([t, label]) => (
        <button key={t} type="button" role="radio" aria-checked={t === theme} onClick={() => onChange(t)}>
          {label}
        </button>
      ))}
    </div>
  );
}
