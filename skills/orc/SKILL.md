---
name: orc
description: Install the orc CLI (ORC, the Open Runtime for Creatives) and start, edit, validate, plan, build and publish an ORC creative project. Use when the user wants to set up orc, start a creative project from a template or from the creatives a team already ships, add an entity, copy, feed, asset, deliverable or variant axis, or understand why orc plans to rebuild something.
---

# Working with ORC projects

ORC describes a creative project as YAML documents in a directory. The `orc` CLI validates the
project, plans what changed since the last build, builds only that, and records the result in the
project's state (`.orc/` by default). `orc.lock`, committed with the project, pins its plugins,
target specs and feed snapshots.

## Install

1. On macOS or Linux: `curl -fsSL https://opencreativeruntime.com/install.sh | sh`. It downloads
   the latest release from https://github.com/layerai/orc/releases, checks its checksum and puts
   the binary in `~/.local/bin`, with no root. If that directory is not on `PATH`, call
   `~/.local/bin/orc`, and ask before editing the user's shell profile.
2. Or with Homebrew: `brew trust layerai/tap`, then `brew install layerai/tap/orc`. Homebrew loads
   casks only from taps the user trusts, so ask before trusting the tap.
3. Otherwise, download a binary from the releases page, or, with Go 1.27 or newer,
   `go install github.com/layerai/orc/cmd/orc@latest`. Do not install a toolchain without asking.
4. Check: `orc --version`.

## Start a project

1. Unpack a template from https://github.com/layerai/orc-starters into the user's chosen
   directory:
   `mkdir -p <dir> && curl -fsSL https://github.com/layerai/orc-starters/releases/latest/download/<template>.tar.gz | tar -xz -C <dir>`.
   In a checkout of orc-starters, copying `templates/<template>/` does the same. Ask which
   template fits when it is not obvious, and before unpacking over existing files:
   - `liveops-event-pack`: a mascot and a tagline cut into UA videos and store tiles.
   - Local templates, which generate real images and video on the user's machine (see
     [Local templates](#local-templates)):
     - `social-teaser`: one key art animated into a 5-second clip for Reels and TikTok.
     - `character-sheet`: a character's references drawn into views and poses, and a spotlight.
     - `app-store-screenshots`: captioned store screenshots from app captures, per locale.
     - `liveops-event-pack-local`: `liveops-event-pack` with real key art and a hero clip.
2. Rename the project in `project.yaml` and replace the example entities, copy and references
   with the user's own.
3. Run `orc init <dir>`, then `orc validate <dir>` and `orc plan <dir>`. When `project.yaml`
   declares `plugins`, `orc init` needs the user's approval first: see
   [Approving plugins](#approving-plugins).
4. Templates without `plugins` route every recipe to the built-in `placeholder` generator, so
   `orc build -y <dir>` runs with no account and its outputs are stand-ins. Every template routes
   tests to the `placeholder` judge, whose verdicts check nothing. Say so; do not present either
   as real.

## Approving plugins

`orc init` installs each plugin under `plugins` in `project.yaml` and asks the user to approve
the hosts it may reach and the credentials it may read. The approval is the user's decision:

1. Tell the user each plugin's name, `source` and version, and what it does in this project.
2. Ask them to approve it.
3. After their yes, run `orc init -y <dir>`, and show them the hosts and credentials it printed
   as granted.

An `orc init` that asks for more than the user approved, such as a new host after `server`
changed, is a new approval: start again at step 1.

## Local templates

The local templates route image and video recipes to the ComfyUI plugin
(`layerai/orc-plugin-comfy`), which calls a ComfyUI server at `http://127.0.0.1:8188` and nothing
else. Before building one:

1. Check ComfyUI answers: `curl -s http://127.0.0.1:8188/system_stats`. If it does not, point the
   user to the setup steps in the orc-starters README, which name the model files each template
   needs.
2. Building runs on the user's GPU and takes time: on an Apple M-series Mac an image takes about a
   minute and a 5-second clip about 35. Tell the user before a build with video. With orc 0.11 or
   newer, `orc build -y --job-timeout 1h <dir>` waits for the clip; otherwise the build stops
   after 30 minutes and running it again resumes the same job.
3. Look at the outputs before calling them done: open the report, and say what looks wrong, such
   as misspelled captions.

## Bring existing work

Before starting a project for a team that already ships creatives, ask what they have: where
their ads run and whether campaigns are live, where creatives and source files come from and live,
where copy and its translations live, what repeats (events, tested variants), and how they measure
and name creatives. Never ask for secrets. Then start from a template as a skeleton and map their
work into it, copying files in and never changing the originals:

- Characters, products and the brand become entities, with their images as `refs`.
- Finished images and videos become a `Material`, and a `Deliverable` with `from: material.<name>`
  ships them, fitted to each target, with nothing generated.
- Copy and its translations become `Copy`; an event calendar becomes a `Feed`; their naming
  convention goes under `naming` in `project.yaml`, so metrics keep matching.
- Ads that differ only by locale or a tested variant become one deliverable with a `matrix`; ask
  before choosing the axes.

An `Import` adopts an asset only through a generator whose `describe` reports `import`, and a live
deliverable only by the ID its publisher plugin gave it. orc cannot adopt an ad it did not
publish: publishing such a deliverable through a publisher plugin puts a new ad beside the live one.
Say so before routing a publisher.

## Editing rules

- Every document starts with `version: orc/v1`, `kind` and `name`, then its own fields, flat.
  Never nest under `metadata` or `spec`, and never put template syntax in YAML.
- Names are lowercase letters, digits, `_` and `-`, unique per kind across the directory.
- Reference other documents by typed address: `entity.yeti`, `copy.tagline`, `asset.key_art`,
  `feed.liveops.end_date`. Paths to files are relative to the file that holds them.
- `recipe` names a task such as `image.key_art` or `video.image_to_video`, never a model. Which
  plugin runs it is decided by `routes.generate` in `project.yaml`.
- A deliverable's matrix axes must be `target`, `locale`, or an axis declared under the
  project's `axes`. Add a new axis to the project before using it.
- Entities are identity (characters, products, places, the brand). Raw files a single asset
  consumes are a `Material`, not an entity.
- Every target a deliverable ships to needs a spec. `targets: { version: ... }` in `project.yaml`
  pins a release of `layerai/orc-targets`; for a target it lacks, add an `orc-targets/v1` file
  to the project. Never invent limits for a spec: take them from the destination's documentation.
- A deliverable's `text` maps the targets' text fields (`primary_text`, `headline`) to copy. A
  field ships only to the targets that have it, and needs a `locale` matrix axis.
- `Test` documents are `brand`, `policy`, or a free-text `assert`, scoped by a `selector` that
  matches labels or axis values. They are judged by the plugin `routes.judge` names.
- A `Feed` is an external JSON source, such as an event calendar. Builds read the snapshot pinned
  in `orc.lock`, never the live source. `on_change: pin` updates it only on `orc feed update`;
  `propose` reports a newer snapshot from `orc plan`; `follow` takes it. A deliverable's
  `expires_with: feed.liveops.end_date` makes `orc publish` take it down after that date.

## After every edit

Run `orc validate <dir>`; fix every error before going on. Then run `orc plan <dir>` and tell the
user what will be created, rebuilt or retired and why, using the reasons the plan prints. Building
can spend money once a real generator is routed: run `orc build` only when the user asks, and show
the plan first. To build exactly the plan the user saw, save it with `orc plan --out plan.json` and
build it with `orc build --plan plan.json`, which refuses if anything changed since.

After a build, run `orc lint <dir>`: it checks copy against each target's text limits (a warning
shows where text is cut, an error where it is rejected) and the built files against the target's
media, size and aspect ratio. Fix errors and report warnings. `orc test <dir>` judges each test
case once and reuses the verdict from the state until the test, the output or the judge changes;
with a real judge it can spend money, so run it when the user asks.

`orc publish <dir>` ships every deliverable that is built, lint-clean and passing its tests, and
lists the rest with the reason each waits. With no publisher routed, it exports to `dist/` for
upload by hand. A publisher plugin ships to a live channel: run `orc publish` only when the user
asks, and show its plan first.

To show the user where the project stands, run `orc report <dir> -o <dir>/report.html` and give
them the file. It is one self-contained page: the graph with what is current or stale, the last
build, lint, tests, what `orc publish` would do, and previews of the built outputs. It only reads,
so run it whenever it helps. `--format csv` gives a row per node, and `--format json` the whole
model.
