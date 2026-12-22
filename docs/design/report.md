# The report, as an app

Status: accepted; being built, one pull request per step of the plan of work. Prototype: a clickable mock on the frostfall test project, with its real nodes,
statuses and plan (the German tagline edited, so seven outputs are out of date). Its media and
provider links are stand-ins.

## Why

`orc report` writes one self-contained page: summary tiles, an SVG graph laid out in Go, an
output gallery, and tables for lint, tests, publishing, metrics and state. It is useful and it
works offline, but it stops scaling at the point where orc gets interesting:

- **Fan-out.** Projects expand over locales, targets and axes. Frostfall's 41 nodes are 15
  declarations; `ua_video` alone is 18 instances. A graph of instances is a wall of boxes, and a
  gallery of them hides the structure people think in (this video, in every locale, for every
  channel).
- **No plan view.** The report shows each node's status, but not what `orc build` would do as a
  whole, nor why: `because` only names direct dependencies, so "one tagline changed" reads as
  seven unrelated rebuilds.
- **No way out to the services.** The state records what plugins made (Layer files, reference
  sets, runs), but only as IDs. Nobody can click from an output to where it lives.
- **Search is substring filtering** over one gallery, and inputs (entities' reference images,
  materials' clips) are never shown at all.
- **Growth.** Every view is Go template plus hand-written DOM code in one 443-line file. Adding
  interaction there gets expensive fast.

## Goals

1. Five views over one model: **Overview, Plan, Graph, Library, State**, plus the existing lint,
   tests, publishing and metrics, which fold into them (below).
2. Still one file by default, that works offline from disk, makes no network requests, and can be
   attached to a ticket. Larger projects get a directory or a local server instead.
3. Links to what plugins made on their services, without the engine knowing any service.
4. No Node to install orc, and every build writes reports that work offline: release binaries,
   `go install` and `go build` in a clone all embed the same app. The site also serves every
   release of it from opencreativeruntime.com, for the viewer there.
5. Fast with 5,000 nodes and 2,000 outputs.

Non-goals: editing the project from the report, running builds from it, hosting reports for
teams (a snapshot-fed service can do that later, reusing the app).

## Architecture

```
web/report/            TypeScript + Preact app, built with Vite to one JS and one CSS file
internal/report/app/   the built bundle, committed, taken by go:embed
internal/report/       Gather builds the model; HTML writes shell + bundle + model JSON
```

- **The app is a static bundle; the data is JSON.** `orc report` writes an HTML shell holding
  the model as `<script type="application/json" id="orc-report">`, and the app.
- **Node to change the app, never to build orc.** Node is pinned in `mise.toml`. The built
  bundle is committed in `internal/report/app/`, so `go install` and `go build` embed it like
  any other file, with no network and no Node. Whoever changes `web/report` runs `mise run
  report:build` and commits both.
  - **CI** builds the app with the pinned Node and lockfile, runs its tests, and fails if the
    result differs from the committed bundle. Vite's output is deterministic for a fixed lockfile;
    the check is what keeps it so.
  - The diff of a built file is noise in review: `.gitattributes` marks
    `internal/report/app/*` as `linguist-generated` and `-diff`.
  - The **site deploy of a release** also uploads the bundle to
    `https://opencreativeruntime.com/report/<tag>/app.js` and `app.css`, such as
    `/report/v0.14.0/`, with `Cache-Control: public, max-age=31536000, immutable` and
    `--no-clobber`. The site's rsync excludes `report/v…`, so its
    `--delete-unmatched-destination-objects` never deletes an older release's app.
- **Every report inlines its app**, as today: the page works offline, from disk or attached to
  a ticket, and makes no requests. Nothing about a report depends on how orc was installed.
- **The viewer on the site.** `opencreativeruntime.com/report/` opens a `report.json` the user
  picks or drops, in the browser, without uploading it. It reads the report's `orc_version` and
  loads that release's app from `/report/v<orc_version>/`, so the site never needs an app that reads
  every old format. `orc report --format json` remains the way to get the file.
- **Preact, not React**: about 4 KB, same model, fine for this size. No UI kit. Two small
  in-house modules replace dependencies: a layered graph layout (a port of today's
  `layout.go`, which moves to the client so declarations can expand in place) and a fuzzy
  matcher. Budget: under 150 KB gzipped for the whole app.
- **Strict page.** A `Content-Security-Policy` meta tag allows only inline script and style,
  `data:` and `file:` media, and `blob:`; no `connect-src`. External links open only on click,
  with `rel="noopener noreferrer"`. Only `https:` URLs a plugin reported are shown as links.

### Outputs and media

| Form | Command | Media |
| --- | --- | --- |
| One file (default) | `orc report -o report.html` | Embedded up to `--max-inline`, else `file://` from the local store, as today |
| Directory | `orc report -o report/` | `report/index.html` plus `report/files/<sha256>.<ext>`, every output and input copied, nothing embedded; zip it and send it |
| Served | `orc report --serve` | A local server on 127.0.0.1 that streams files from the project's storage, so it works with remote storage (S3, Layer) as well; reloads when the state changes |

The one-file form gets thumbnails: images over 64 KiB are embedded as a 480 px JPEG, with the full
file linked, so a 200-output report stays a few MB. Videos keep `preload="metadata"`. orc warns
when a one-file report passes 50 MB and suggests the directory form.

## The model

The report's JSON grows a `format` number so the hosted viewer can refuse what it cannot read. It
stays the report's, not a contract; [snapshots](../snapshot.md) remain the contract for programs.
Additions to `Gather`:

- **`plan`**: the build plan as `orc plan --json` writes it (changes, moves, adopted
  publications), and each change's **root causes**: the changed inputs its `because` chain leads
  to. Computed by walking `because` until a `changed` input, a new dependency or a changed lock
  entry (a feed snapshot, the targets release, a plugin).
- **`saved_plan`**, with `orc report --plan plan.json`: the saved plan and whether a build would
  still carry it out, using the same comparison `orc build --plan` does, and what differs if not.
- **`group`** on every node: its declaration, `kind.name` (targets group as `target.*`), so the
  graph and library can collapse instances.
- **`resources`** on nodes and files, as the snapshot has them, with `url` when a plugin reports
  one (below).
- **Input previews**: the files an entity or material reads (reference images, clips, logos) go
  into `files` beside outputs, by project path, so the library can show them.
- **`state`**: what the state store is and its version, and the records the report does not
  show elsewhere (names and versions issued, metrics imports, resources of retired things).

## Views

One shell: a header with the project, when the report was written and by which orc, a global
search, and tabs. Every view opens the same **details panel** for a node. The URL hash keeps the
view, the selection and the filters (`#/library?locale=de&sel=asset.vo[de]`), so a link into a
report opens where it was sent from.

### Overview

One sentence first: what a build would do and why ("7 outputs are out of date because 1 input
changed"), with a button to the plan. Then tiles that each open a view: outputs, current, to
rebuild, tests, publishing, lint. Then the last build (when, how long, what failed) and what blocks
publishing.

### Plan

What `orc build`, then `orc test`, then `orc publish` would do, in that order.

- Counts by action: create, rebuild, resume, import, retire, unchanged.
- **Grouped by root cause.** Each changed input is a card: its ID, where it is declared, what it
  says now (a copy's text, an entity's files), and every rebuild it causes, as a tree: direct
  rebuilds first, the rest indented under what they come through. Each rebuild shows the
  thumbnail of its last build, which the build replaces. Creates, imports and retires follow as
  their own groups; moves and adopted publications last.
- **Saved plan**: with `--plan`, a banner that it matches (and `orc build --plan` would build
  exactly this), or what changed since.
- Tests to judge and publications that follow, with why each deliverable is blocked.

What changed in an input is limited to what it is now: the state keeps hashes, not the old
prompt or text. See open questions.

### Graph

- **Declarations by default**, one box per `kind.name`, with its instance count and a bar of its
  instances' statuses. A toggle shows every instance; expanding one declaration in place is the
  next step.
- Layered left to right: inputs, assets, deliverables. Ordered by barycenter, as today.
- Selecting a box lights up what it is made from and what it feeds, and dims the rest.
- **Only what the plan touches** dims everything the build leaves alone.
- Filter by axis value (`locale=de`) to see one slice. Pan and zoom; a minimap past 200 boxes.
- SVG up to about 1,500 boxes; past that, canvas.

### Library

The project as a catalog, for creative review rather than debugging.

- **Shelves** by kind: entities (their reference images), materials, copy (every locale side by
  side), assets, deliverables. Each card is the media at its true aspect ratio, with a flag when it
  is out of date.
- **Facets** for kind, status, every axis (locale, target, opening, …) and plugin or model, with
  counts that follow the other facets.
- **Fuzzy search** over ID, prompt, copy text, target, plugin and model, plus `key:value` filters
  (`status:stale`, `locale:de`, `target:reels`). The same matcher drives the header's search,
  which jumps to any node from any view.
- **Matrix**: a declaration as a table, locales down, its other axes across. Gaps (a combination
  never built) and stale cells stand out at once. This is the view to review a campaign in.
- A lightbox steps through what the filters show with the arrow keys.

### State

What the state records, as tables: every node with its status, hash, when and by which plugin it
was built, its outputs and the resources plugins made of it, each linked; filters for built, out
of date and inputs. Then publications and creative names by version, test verdicts, metrics
imports, feeds and plugins (from `orc.lock`), and the last build. Lint findings go here too, by
file and line.

### Theme

Light and dark, following the system by default. A three-way control in the header (System,
Light, Dark) overrides it.

- **System** follows `prefers-color-scheme` and changes live when the OS switches, without a
  reload.
- An override is kept in `localStorage` under `orc-report-theme`, so it holds across every
  report the browser opens from disk (browsers give `file:` pages one shared store) and across
  reloads of `--serve`. Choosing System clears it.
- `#/…?theme=dark` in the URL wins over both, for screenshots and for linking.
- No flash on load: a few lines of inline script in the shell's `<head>` set
  `data-theme` on `<html>` before the app and its styles load.
- Every color is a CSS variable with a light and a dark value: ground, panels, ink, lines,
  links, and the status colors, which get lighter shades in dark mode to keep 4.5:1 against
  their background. `color-scheme` is set to match, so scrollbars and form controls follow.
- Media is never tinted. Panels behind media use a neutral gray in both themes, and transparent
  images get a checkerboard, so a logo meant for a dark background still reads.
- The Vitest suite checks every text and status color against its background in both themes.

### Details panel

Everything about one node: its media (all files of its last build), status and why, what the
plan does to it, links to the services, how it is made (recipe, plugin, model, prompt, text),
where it is declared, axes and labels, tests and their verdicts, publication and creative names,
hash, and the nodes it is made from and used by, each one click away. For a declaration, its
instances.

## Links to the services

Plugins report resources as `{of, key, id}`. A URL needs more than an ID (Layer's links need the
workspace, for one), and the engine must not know any service's URL scheme. Options:

1. **The plugin reports a URL with the resource.** `Resource` gains an optional `url`. orc keeps
   it in the state beside the ID and shows it.
2. Link templates in the plugin's `describe` (`https://app.example.com/files/{id}`), filled in by
   orc. Rejected: it cannot reach anything the plugin learns from its service, and it is text
   templating the project avoids elsewhere.
3. A `links` export orc calls at report time. Rejected: the report would load every plugin, and a
   report only reads.

**Decided: option 1.** The `url` is optional; a resource without one shows its ID only.

- `sdk.Resource` and `internal/resource.Resource` gain `url` (`omitempty`), mirrored as AGENTS.md
  asks. orc keeps it as it keeps the key, never reads it, and drops one that is not `https:`.
  Reporting the resource again (a new ID, or the same one with a new URL) replaces it.
- Plugins report the things worth opening. For Layer: files (already reported), reference sets
  for entities (already reported), and **the generation run**, as a resource of the asset, with
  the URL of the run in its session. A run is something the plugin made, and passing its ID back
  is harmless; it also gives "open in Layer" for every generated asset.
- Publications already carry a URL; the report shows it the same way.
- The state's format does not change: the field is optional, and a release of orc that does not
  know it drops it on save, which only loses links, not anything decided from.
- The snapshot's `resources` gain `url` too, so dashboards fed by snapshots get the links.
- testgenerator reports a URL (resources travel over the generator protocol), and a test in `internal/build` shows it reaches the state and that a
  `javascript:` URL does not.

The labels the panel shows ("File", "Generation run") come from the kind of thing the resource is
of: a store reference is a file, a node is its kind. A plugin that wants its own label can add
`label` later; it is not needed to start.

## Performance

- The model for 5,000 nodes is about 3 MB of JSON; parse once, index by ID.
- Library grids virtualize past 300 cards. Thumbnails decode lazily.
- Layout runs in a worker past 1,000 boxes.
- Search: the matcher is linear over a precomputed lowercase haystack per node; 5,000 nodes take
  well under 10 ms per keystroke.

## Testing

- Go: `Gather` tests for root causes, saved-plan comparison, groups, input files and resource
  URLs; a test that `HTML` writes the shell with the model and the embedded bundle.
- App: Vitest for the matcher, root causes and the layout; one Playwright smoke test that opens a
  report of frostfall written by the test suite and visits each view.
- CI: build the app, run its tests, and compare the build with the committed bundle. The smoke
  test runs with the network blocked, so a request from the page fails it.

## Plan of work

Each step is one pull request and leaves `orc report` working.

1. **Scaffold.** `web/report`, the build, the committed bundle and CI's check of it, the release
   upload to `/report/<tag>/`, the shell and `format`. The app reaches parity with today's page: overview, graph (instances), gallery as
   the library's grid, state, lint, tests, publishing, metrics, details panel. Old template
   removed.
2. **Library.** Facets, fuzzy search, header search, matrix, input previews, thumbnails,
   lightbox.
3. **Plan.** Plan in the model, root causes, the plan view, `--plan`.
4. **Graph.** Declarations, lineage highlight, plan overlay, axis filter, pan and zoom.
5. **Links.** `url` on resources (SDK, engine, snapshot, testgenerator), the panel's links; then the
   Layer plugin reports runs and URLs, in its own repo.
6. **Directory and serve.** `-o dir/` and `--serve`.
7. **Viewer on the site.** `/report/` opens a `report.json`. Can come any time after 1.

Steps 2 to 5 are independent after 1. README, `site/agents.md` and `skills/orc/SKILL.md` change
with the flags in steps 3 and 6.

## Open questions

- **What changed, not just that it changed.** To show "the prompt changed from A to B", the state
  would have to keep what each node was built from: the prompt, text and model, not just their
  hash. A small `built_from` record per node would do, at the cost of state size; copy text is the
  common case. Worth a design of its own.
- **Cost.** A plan view could say what a build would cost if generators could estimate (Layer
  can). That is a new optional generator function; out of scope here.
- **History.** Snapshots written after every command could give a timeline ("what changed since
  Tuesday"). The report would need to read them from the state store.
- **Editor links.** "Defined in assets/assets.yaml:15" could open the editor (`vscode://file/…`).
  Needs a setting, since there is no safe default.
