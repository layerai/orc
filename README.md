# ORC: Open Runtime for Creatives

[![ci](https://github.com/layerai/orc/actions/workflows/ci.yml/badge.svg)](https://github.com/layerai/orc/actions/workflows/ci.yml)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

`orc` builds creative projects described in YAML. A project lists its identities (a brand, a
character, a product), its copy, the assets it makes and the deliverables it ships to each
destination. `orc plan` shows what changed since the last build; `orc build` builds only that and
records what was built from what in its state.

ORC is to creative production what Terraform is to infrastructure: a declarative project, a plan
before every change, a state that records the result, and plugins for everything outside the core.

> Status: early. The format and the engine change without notice until `orc/v1` is
> frozen.

## Quickstart

With a coding agent that can run commands (Claude Code, Codex, Cursor), paste:

```text
Set up ORC for me: read https://opencreativeruntime.com/agents.md and follow it.
```

It installs `orc`, starts a project from a template and builds it once, with no account. The guide,
the [skill](skills/orc/SKILL.md) agents use for ORC work and the site are in [`site/`](site), and
deploy with each release.

Or install it yourself on macOS or Linux, as one binary in `~/.local/bin`:

```sh
curl -fsSL https://opencreativeruntime.com/install.sh | sh
```

Or with Homebrew:

```sh
brew trust layerai/tap
brew install layerai/tap/orc
```

Homebrew 7 loads casks only from taps you trust, so skipping `brew trust` gives
`No available formula or cask`.

Or download a binary from [Releases](https://github.com/layerai/orc/releases), or install with Go:

```sh
go install github.com/layerai/orc/cmd/orc@latest

orc init testdata/frostfall
orc validate testdata/frostfall
orc plan testdata/frostfall
orc build -y testdata/frostfall
orc lint testdata/frostfall
orc test testdata/frostfall
orc publish testdata/frostfall
```

The example routes every recipe to the built-in `placeholder` generator, which makes stand-in
outputs, and its tests to the `placeholder` judge, which passes them without checking. So the
whole cycle runs with no account, plugin or GPU. The first command downloads the target specs the
project pins. Edit `copy.yaml` or a reference image and run `orc plan` again to see only the
dependent outputs go stale.

## A project

A project is a directory. Every `*.yaml` file under it is read and merged, and a file may hold
several documents separated by `---`. Each document is flat:

```yaml
version: orc/v1
kind: Entity
name: yeti
labels: {franchise: frostfall}
type: character
refs: { front: refs/yeti_front.png, back: refs/yeti_back.png }
prompt: a white yeti with two curled horns
```

| Kind | What it is |
| --- | --- |
| `Project` | The root: plugins, storage, state store, routes, locales, declared variant axes, the pinned target specs and the naming convention |
| `Entity` | An identity every generation must stay consistent with: character, object, scene, animation, general or brand |
| `Material` | Raw files specific assets consume, such as gameplay captures |
| `Copy` | Text in every locale it exists in |
| `Feed` | An external source that changes on its own; builds use a pinned snapshot |
| `Asset` | An intermediate output, made once and reused; `recipe` names a task, never a model: the project's route for the recipe picks the plugin and the model |
| `Deliverable` | What ships; a `matrix` expands into one output per target, locale and axis value, and `text` maps the target's text fields to copy |
| `Test` | A model-judged assertion over deliverables: `brand`, `policy`, or a free-text `assert`, scoped by a `selector` |
| `Import`, `Moved` | State declarations: adopt what already exists, or carry records over a rename ([Importing and moving](#importing-and-moving)) |

References are typed addresses: `entity.yeti`, `copy.tagline`, `asset.key_art`,
`feed.liveops.end_date`. Relative paths resolve from the file that holds them.

### Tidying files

How documents spread across files is up to you, and three commands rewrite files without changing
what they mean, so no output goes stale:

- `orc fmt` orders each document's keys (`version`, `kind`, `name`, `labels`, then the kind's
  fields) and indents with two spaces, keeping comments. `orc fmt --check` fails on an
  unformatted file without writing it.
- `orc split` gives every document of a multi-document file its own file, named after the
  document (`yeti.yaml`), or after its address (`entity.yeti.yaml`) when that name is taken.
- `orc merge` combines the files of each directory into one named after the directory
  (`assets/assets.yaml`), documents ordered by kind.

Documents never change directory, so relative paths keep resolving. `split` and `merge` take
`--dry-run` to show the changes first.

### Projects outside files

A tool that keeps a project somewhere other than files, such as a database behind an editor, can
move it as one JSON bundle. `orc pack` writes every YAML file of the project, by its path, each
document with its keys in canonical order, and `orc.lock`:

```json
{
  "format": 1,
  "files": [
    {
      "path": "entities/yeti.yaml",
      "documents": [
        {"version": "orc/v1", "kind": "Entity", "name": "yeti", "type": "character", "refs": {"front": "refs/yeti_front.png"}}
      ]
    }
  ],
  "lock": {"version": 2, "plugins": {}}
}
```

`orc unpack -f bundle.json` writes it back as YAML files in canonical form, so a project that
goes through a database and back diffs cleanly, and no node's hash changes. It fails when the
project holds YAML files the bundle does not, unless `--prune` removes them, and `--dry-run` shows
the changes first. A bundle leaves out comments, and every file that is not YAML: the files
documents point to, such as an entity's reference images, travel apart, at the same paths.

## How it decides what to build

Every node's hash covers its own fields, the files it reads, the plugin that builds it (its
release and its `config`) and the model its route names, and the hashes of everything it depends
on. Upgrading or reconfiguring a plugin rebuilds what it built, and nothing else. `orc plan`
compares those hashes with the state:

```
  ~ copy.tagline[de]                                   changed
  ~ asset.vo[de]                                       rebuild (copy.tagline[de] changed)
  ~ deliverable.ua_video[meta.reels,de,reward]         rebuild (asset.vo[de] changed)
  ...
Plan: 0 to create, 7 to rebuild, 0 to retire, 22 unchanged.
```

A target's hash covers only the parts of its spec that change a conformed file (media, aspect
ratios, size), so a new text limit reruns lint without rebuilding anything.

## State and the lock

A project keeps two records, in two places:

- **`orc.lock`**, in the repo: the plugins the project uses, with their checksums and the
  permissions you approved, the release of target specs it builds against, and the snapshot of
  every feed it reads. It changes when the project's dependencies change, and is reviewed like
  any other change.
- **The state**, in a state store: every node's hash, the outputs it produced, the generator jobs
  in flight and the verdict of every test case. It changes on every build.

By default the state lives in `.orc/state.json`, next to the local storage's outputs in
`.orc/store`, both ignored by git. To share it, as with a Terraform backend, point `state` in
`project.yaml` at a store everyone who builds the project can reach:

```yaml
storage: layer
state: {type: s3, bucket: acme-orc, key: frostfall.json, region: us-east-1}
```

State stores are built into `orc`, not plugins:

| Type | Settings | Credentials |
| --- | --- | --- |
| `local` | `path` (default `.orc/state.json`) | none |
| `s3` | `bucket`, `key`, `region`, `profile`, `endpoint`, `use_path_style`, `kms_key_id` | the AWS SDK chain: `AWS_*` variables, shared config, SSO, instance roles |
| `gcs` | `bucket`, `key`, `kms_key` | Application Default Credentials; `STORAGE_EMULATOR_HOST` for an emulator |
| `azurerm` | `storage_account`, `container`, `key`, `endpoint` | `AZURE_STORAGE_SAS_TOKEN`, `AZURE_STORAGE_KEY` (or Terraform's `ARM_*`), else Microsoft Entra ID: a service principal (`AZURE_TENANT_ID`, `AZURE_CLIENT_ID`, `AZURE_CLIENT_SECRET`), workload identity (`AZURE_FEDERATED_TOKEN_FILE`), `az login`, or a managed identity |
| `pg` | `key`, `conn_str` (no password), `schema` (default `orc_state`), `skip_table_creation` | `PG_CONN_STR`, `PGPASSWORD`, `~/.pgpass` and the other libpq variables |
| `kubernetes` | `key` (ConfigMap `orc-state-<key>`), `namespace`, `config_path`, `context` | the kubeconfig (tokens, client certificates, exec plugins such as EKS's, GKE's and AKS's), or the pod's service account |
| `http` | `address` | `ORC_STATE_HTTP_TOKEN`, or `ORC_STATE_HTTP_USERNAME` and `ORC_STATE_HTTP_PASSWORD` |

Settings say where the state is; secrets stay in the environment. `orc` rejects a password in
`conn_str` or `address`. The `http` store speaks plain conditional HTTP: `GET` returns the state
with an `ETag`, or 404 when there is none, and `PUT` sends `If-Match` with the `ETag` it replaces,
or `If-None-Match: *` for the first write, expecting 412 when that no longer holds. A `kubernetes`
state is one gzipped ConfigMap, so it holds at most 1 MiB compressed.

Builders share a store without a lock held for the whole build, so there is never a lock to break
after a crash. Every save is a compare-and-swap on the version the builder read: an S3 or Azure
ETag, a GCS generation, a Kubernetes `resourceVersion`, a version column in Postgres. When someone
else saved in between, `orc` reads the newer state, applies its own changes to it, record by
record, and saves again. Two builds of different nodes keep both; for the same node, the last save
wins. A save outlives Ctrl-C, so an interrupted build keeps what it finished and the jobs it paid
for. Turn on versioning for a bucket that holds a state, to recover from a bad write.

A service that shows a project, such as a dashboard or a build service, needs its whole graph, not
only the nodes the state records. Add `snapshot: true` to the state settings and every command that
saves the state also writes a snapshot beside it: every node, with whether it is current, new or
stale and why, what was built and where it was published, in a versioned JSON format. `orc
snapshot` prints one, and `orc snapshot --write` saves one ([format](docs/snapshot.md)).

The state names its project, and `orc` refuses one another project wrote. Moving the state between
stores is copying the document: `orc` has nothing to migrate, and the settings are in no hash.

A lock written by an earlier `orc` also holds the build records. The first command that opens the
project moves them into the state and rewrites the lock without them.

## Plugins

Everything outside the core is a plugin: a WebAssembly module, run in a sandbox, that reaches the
outside world only through `orc`. A project declares its plugins and routes work to them:

```yaml
plugins:
  layer: { source: layerai/orc-plugin-layer, version: "~> 0.1" }
routes:
  generate:
    "image.*": layer
```

A generate route can also name the model the plugin uses for the recipes it matches. Pinning models
in the routes keeps assets free of vendor names, so moving a recipe to another plugin or model is
one line in `project.yaml`:

```yaml
routes:
  generate:
    "image.*": layer
    "image.key_art": { plugin: layer, model: flux-1.1-pro }
```

`orc` passes the model to the plugin as is, and `orc plan` shows it. It is part of the hash of
every asset the route builds, so changing it rebuilds those assets and what is made from them.

When one asset needs a setting only its generator understands, such as a different model for that
asset alone, put it in the asset's `annotations`. Each key starts with the domain of the plugin
that reads it, which the plugin lists in its `describe`:

```yaml
version: orc/v1
kind: Asset
name: hero_clip
recipe: video.image_to_video
from: asset.key_art
annotations:
  fal.ai/model: bytedance/seedance-2.5
  comfy.org/checkpoint: wan2.2_i2v_14B.safetensors
```

A plugin receives only the annotations in its own domains, and only those are part of the asset's
hash: changing `comfy.org/checkpoint` while the recipe is routed to fal rebuilds nothing. So an
asset can carry settings for several generators, and moving its route between them is still one
line. `orc validate` warns about an annotation that none of the project's plugins reads. What an
annotation means, and whether it overrides the route's model, is up to the plugin.

`orc init` installs each plugin and shows what it asks for: the hosts it may call and the
credentials it needs. Once you approve, `orc.lock` records the plugin's version, checksum and
permissions, and `orc` enforces them on every call. A plugin never sees a credential: `orc` adds it
to the plugin's requests itself. Credentials come from `ORC_CREDENTIAL_<NAME>` or
`~/.config/orc/credentials.yaml`. See the [plugin protocol](docs/design/plugin-protocol.md).

Generation runs as jobs: `orc build` submits each asset to its generator, records the job in
the state, and polls until it is done, so an interrupted build resumes its jobs instead of paying
for them again. It waits up to 30 minutes for each job; a slower one, such as a video on a laptop
GPU, stays in the state for the next build, or `--job-timeout 2h` waits longer. `orc test` and
`orc publish` take the same flag. To write a plugin in Go, use the SDK in [`sdk/`](sdk)
(`go get github.com/layerai/orc/sdk@latest`, released with tags `sdk/vX.Y.Z`); a complete example is
[`testdata/plugins/testgenerator`](testdata/plugins/testgenerator).

An asset a person must sign off on before anything is built from it, such as a hero video, asks
for a review:

```yaml
version: orc/v1
kind: Asset
name: hero
recipe: video.generate
prompt: A sled crests the hill at dawn
review: approve
review_timeout: 72h
```

The generator's service runs the review: once the files are made, its job waits at a link where a
person approves them, or makes others and approves those. `orc` shows the link, builds everything
not made from the asset, and holds the rest. At a terminal `orc build` keeps polling until every
review is done; with `--input=never`, or `--json`, it ends once nothing else can be built, with
exit code 3, and the next build picks the review up where it was. An asset that gains a review
after it was built is reviewed as it is, not generated again; files the person replaces rebuild
what is made from them. `review_timeout` (like `72h` or `3d`) cancels a review that waits longer,
and fails the asset. Neither field is in the hash, `orc publish` holds a deliverable until every
asset it is made from is approved, and only generators whose `describe` sets `generator.review`
run reviews. See the [reviews design](docs/design/reviews.md).

A build someone approves before it runs, as in a review step or a hosted runner, can save the
plan and build exactly that plan. `orc plan --out plan.json` writes it; `orc build --plan
plan.json` computes the plan again and builds without asking only when it is the same: the same
outputs, at the same hashes, with the same plugins approved in `orc.lock`. Otherwise it builds
nothing and says what changed. A build of the plan that stopped partway, on a failure or an
interrupt, can be run again with the same plan: what it already did still matches. `orc plan --json` prints the plan in the same form. `orc build --json` writes one JSON
object per line to stdout, the plan, then each step (`started`, `submitted`, `resuming`,
`canceled`, `retrying`, `built` with the output references, `imported`, `waiting` with the
review's `url`, `reviewed` with who approved it as `by`, `failed`), then `done` or `error`, for a
program to show the build as it runs. `done` lists what is `waiting` and `held` for a review:

```json
{"event":"submitted","at":"2026-12-20T21:58:01.2Z","node":"asset.key_art","job":"j-41","message":"submitted asset.key_art (job j-41)"}
```

Outputs are stored in the local store, `.orc/store`, unless `storage` names a plugin that stores
them somewhere everyone building the project can reach:

```yaml
storage: layer
```

The plugin only says where each file goes and where to fetch it; `orc` moves the bytes itself,
within the plugin's approved hosts, and checks every download against its hash. The local store
stays in front as a cache, so each machine downloads an output once, and a build uploads only what
the storage does not hold. Point `state` at a shared store too, so everyone sees what was built.

### Available plugins

| Plugin | Source | What it does |
| --- | --- | --- |
| Layer | `layerai/orc-plugin-layer` | Generator and judge: images, video, audio and 3D on any model [Layer](https://layer.ai) offers |
| fal | `layerai/orc-plugin-fal` | Generator: images, video and audio on any model on [fal.ai](https://fal.ai) |
| ComfyUI | `layerai/orc-plugin-comfy` | Generator: runs built-in ComfyUI workflows on a server you run, fully local if it is on your machine |
| Google Drive | `layerai/orc-plugin-gdrive` | Publisher: uploads deliverables to a Drive folder, and trashes the versions they replace |
| git | `layerai/orc-plugin-git` | Publisher: commits deliverables to a branch of any git repository over HTTPS, their files in Git LFS |

To find more, including plugins by others, search GitHub for the
[`orc-plugin`](https://github.com/topics/orc-plugin) topic. If you publish a plugin, add that topic
to its repository so others can find it.

## Targets

Every deliverable ships to a target, such as `meta.reels`, and every target has a spec in the
[`orc-targets/v1`](https://github.com/layerai/orc-targets) format: the media it takes, its aspect
ratios and size, file size and text limits. A project pins a release of the specs:

```yaml
targets: { version: 0.4.0 }   # source defaults to layerai/orc-targets
```

`orc` downloads the release once into its cache (`$ORC_CACHE_DIR`, or the user cache directory),
and `orc build` records its digest in `orc.lock`; a release that changes after that is refused. Any
`orc-targets/v1` file in the project adds a spec, or overrides the release's spec with the same
`id`.

When a deliverable is built, its files are conformed to the target: PNG and JPEG images are scaled
and center-cropped to the target's size, or cropped to its nearest aspect ratio. Other files pass
through unchanged; reshaping video and audio is work for a generator recipe.

## Importing and moving

Two kinds of document change the state instead of the outputs, like Terraform's `import` and
`moved` blocks. Neither is in any hash, and both are reviewed with the rest of the project.

An `Import` adopts what already exists, so a project that started before `orc` does not make it
again:

```yaml
version: orc/v1
kind: Import
name: key_art
to: asset.key_art   # an asset, or one instance of it: asset.vo[de]
id: img_8f2c        # what the generator the asset's route names knows it by
---
version: orc/v1
kind: Import
name: reels_ad
to: deliverable.ua_video[meta.reels,en,reward]
id: "120211234"     # what its publisher published it as
```

For an asset, `orc plan` lists `import` in place of `create`, and `orc build` asks the generator
for the files of what it made (`generator_import`) instead of generating them. The state records
them at the asset's hash, so the asset is current until what it is made from changes, like one
`orc` built. For a deliverable, the state records the publication as out of date, so the next `orc
publish` replaces the live one with the deliverable as `orc` builds it, instead of publishing a
second. An import happens once: when the state holds the asset's outputs or the deliverable's
publication, it does nothing, and the document can go.

A `Moved` says a document was renamed. A node's hash covers its name, so without one a rename
rebuilds the node and everything made from it:

```yaml
version: orc/v1
kind: Moved
name: cover
from: asset.key_art
to: asset.cover
```

Its build records, test verdicts, publications and plugin resources move to the new name. Each
carries over as current only if the node was built from exactly what it is now, apart from the
names; what also changed rebuilds under its new name. Entities, materials, copy, assets,
deliverables and tests can move; moves can chain (`a` to `b`, then `b` to `c`). A feed cannot,
since `orc.lock` pins its snapshot under its name.

Every command that saves the state keeps the moves and imported publications it applied. For a
one-off change, `orc state` does the same without a document:

```sh
orc state list                                   # outputs the state records, and where each stands
orc state import asset.key_art img_8f2c          # import now
orc state mv asset.key_art asset.cover           # after renaming the document
orc state rm 'asset.vo[de]'                      # forget, without retiring anything
```

## Feeds

A `Feed` is a source that changes on its own, such as a live-ops calendar or a list of trends.
Builds never read the source: they read the snapshot of it pinned in `orc.lock`, so every machine
builds from the same data, and a new snapshot shows up in review as a diff of the lock.

```yaml
version: orc/v1
kind: Feed
name: liveops
source: https://cms.frostfall.example/events/winter.json
use: facts
on_change: follow
```

orc fetches `http(s)://` and `file://` sources itself, as JSON; a plugin named in `routes.feeds`
resolves any other scheme. The first command that needs a feed pins its first snapshot, and
`on_change` decides when a newer one replaces it:

- `pin`: only when you run `orc feed update`;
- `propose`: `plan`, `build` and `publish` say a newer snapshot is waiting, and keep the pinned
  one until `orc feed update`;
- `follow`: `plan`, `build` and `publish` take it.

A feed that cannot be read keeps its snapshot, with a warning. References read into a snapshot:
`feed.liveops.end_date` is a value, and `feed.trends#8a1f` is the item whose `id` is `8a1f`. An
asset `from` a reference rebuilds only when the value it reads changes, not when anything else in
the feed does.

A feed can also schedule deliverables. `publish_from` and `expires_with` each name a feed value that
holds a date or an RFC 3339 time:

```yaml
publish_from: feed.liveops.start_date
expires_with: feed.liveops.end_date
```

A date in `publish_from` counts from the start of that day in UTC, and one in `expires_with` lasts
to the end of it, so this deliverable is out on both its start and end dates. Until `publish_from`
comes, `orc publish` lists the deliverable as scheduled and holds it back without failing; one
already out when its date moves later is retired until the new date. Once `expires_with` has
passed, `orc publish` retires the deliverable and does not publish it again. Neither date is in the
deliverable's hash: moving one changes when it ships, not what it is. orc publishes nothing on its
own, so a deliverable goes out at the first `orc publish` after its date: run it on a schedule, such
as a CI job every hour.

## Lint and tests

`orc lint` checks every deliverable against its target's spec, with no plugin:

- the copy each `text` field ships with: past the `hard` limit is an error, past the `truncates`
  limit a warning that shows where the cut falls. A target can count full-width characters as two,
  as TikTok does, and a field ships only to the targets that have it;
- the files of its current build: media kind, size, aspect ratio, file size, and the duration of
  video and audio. orc reads durations from MP4, QuickTime and WAV files in pure Go; a file whose length
  it cannot read exactly is not checked;
- unverified specs, as warnings.

Safe zones are not checked: that needs to know where text sits in a frame, which is a judge's job.
Placeholder stand-ins are skipped.

`orc test` runs each `Test` on every built deliverable its `selector` matches, by label or by axis
value (`{ channel: paid }`, `{ target: meta.reels }`). The judge `routes.judge` names gives each
case a verdict, and the state keeps it, so a case is judged again only when the test, the output
or the judge (its release, its `config` or its model) changes. Like a generate route, `routes.judge`
can name the model to judge with: `judge: { plugin: layer, model: claude-opus-5-5 }`. A judge plugin gets the test, the entity it checks against, the built files
and the target's spec, safe zone included. Judging runs as jobs, like builds: `orc test` says how
many cases it will send and asks first (`-y` skips the question), and an interrupted run resumes
its jobs. Outputs that are only placeholder stand-ins are never sent to a judge plugin.

## Publishing

`orc publish` ships every deliverable that is ready: its build is current, lint finds no error in
it, and every test that selects it has passed. Anything else is listed with the reason it waits,
and the command fails so a pipeline notices. Each deliverable goes to the publisher `routes.publish`
or its own `publish_with` names. Without one, the built-in `core` publisher exports it to `dist/`
(files named with its creative name, and a `manifest.json` with the name, target and text) for
upload by hand.

orc keeps where each deliverable was published, with the hash it was published at, so a run
publishes only what changed: a changed deliverable goes to its publisher again, which replaces the
old version, and one that left the project is retired. Before calling a publisher plugin, `orc
publish` shows its plan and asks (`-y` skips the question); `-l key=value` publishes only the
deliverables whose label or axis matches.

### Creative names

Every version of a deliverable goes out under a creative name of its own, which publishers use as
the creative's name at the destination. MMPs report metrics by that name, so it is how metrics
are matched back. The naming convention in `project.yaml` lists the fields a name is made of:

```yaml
labels: { code: ff }
naming:
  separator: "_"
  fields: [project.labels.code, deliverable, target.network, locale, axes.opening]
  networks:
    applovin: { fields: [project.labels.code, deliverable, locale, axes.opening] }
```

`ua_video[meta.reels,en,reward]` then publishes as `ff_ua_video_meta_en_reward_v1`, and as `_v2`
once it changes. The fields are `project`, `project.labels.<label>`, `deliverable`, `target`,
`target.network`, `target.placement`, `locale`, `axes.<axis>`, `labels.<label>` and `version`.
Values are lowercased, and every run of other characters than letters and digits becomes the
separator. orc appends the version unless the convention places it. Without a convention, a name
is the deliverable and its axis values: `ua_video_meta_reels_en_reward_v1`.

orc keeps every name it issues in the state, with the version it was issued for, and never issues
a name to anything else. An instance whose name another one shares, or whose name is longer than
its target's `name.max_length`, is held back with the reason; `orc validate` warns about both. A
new convention rebuilds nothing, and applies to what is published next.

## Metrics

Metrics are what was measured about published deliverables: spend, installs, ROAS. They come in by
import, never from a build. Metrics plugins, such as one for an MMP, are routed by target:

```yaml
routes:
  metrics:
    "meta.*": appsflyer
    "tiktok.*": appsflyer
```

```sh
orc metrics import                       # asks each metrics plugin about what was published
orc metrics import --source appsflyer --since 2026-12-01
orc metrics import --csv appsflyer-december.csv
```

Each plugin is asked about the creative names published to its targets, from where its last
import ended, less the days its numbers take to settle, so settling numbers are read again. A
publisher whose destination renames creatives reports the name it shows, and rows under either name
match.

A CSV file has a `name` column with the creative name, a `date` column (or `period_start` and
`period_end`), optional `cohort` and `external_id` columns, a `dim.<name>` column per dimension
such as `dim.country`, and a column per metric. Cohort metrics carry their day count: `roas_d7`,
`retention_d1`. Rows are matched to the deliverable version their name was issued for, ignoring
case; rows that match nothing are counted, not listed. Importing a row again, with the same name,
period, cohort and dimensions, replaces it, so numbers that settle later can simply be imported
again. orc stores each import in the storage as immutable files, one per source and month, indexed
in the state; a storage plugin that keeps metrics itself, such as one backed by a database, gets
them instead and answers `orc report`'s questions ([design](docs/design/metrics.md)).

## Reports

`orc report` writes where a project stands, without building, judging or publishing anything: what
`orc build` would do and why, the node graph and what is current, new or stale in it, what the state records for every node, what
the last build did, lint findings, test verdicts, what `orc publish` would do with each
deliverable and the name it publishes under, the metrics of the last 7 days by deliverable version
(`--since 2026-12-01` or `--since 30d` for another period), and the feeds and plugins `orc.lock`
pins.

```sh
orc report -o report.html          # one self-contained page
orc report -o report/              # index.html, with every file beside it in report/files/
orc report --serve                 # on 127.0.0.1, from the project's storage; reloads as it changes
orc report --plan plan.json -o report.html   # and whether a saved plan still holds
orc report --format csv > nodes.csv
orc report --format json
```

The format follows the output file's extension, or `--format`; without `-o` the report goes to
standard output. The HTML page needs nothing but a browser and works offline: its app, styles and
data are inside it, and so are previews of the outputs and of the files inputs read, such as an
entity's reference images. It has an overview; the plan, with every rebuild under the change it
comes from (one edited tagline, and the voice-over and videos that read it), then what `orc test`
and `orc publish` would do; the graph, by declaration or by instance, with what the plan touches
and one slice of the axes (`locale=de`); the state; a details panel for any node, with links to what plugins made of it on their services (a
plugin reports an https `url` with a resource); and a library: everything on shelves by kind, with fuzzy search and `key:value` filters
(`status:stale locale:de`), facets, a matrix of one declaration's instances (locales down, the
other axes across) and a lightbox. `/` searches from any view. It follows the system's light or
dark mode unless you pick one. An image over 64 KiB is embedded as a 480 px thumbnail and shown
whole from disk; an output larger than `--max-inline` (16 MiB by default) is shown from the local
store by its `file://` URL instead, which works on the machine that wrote the report. For a
project with many outputs, `-o report/` writes the page with every output and input copied beside
it, named by its hash, nothing embedded: zip it and send it. `--serve` serves the report on this
machine (`--addr`, loopback only), streaming every file from the project's storage, so it works
with remote storage too, and reloads the page after a build or an edit. With
`--plan`, a plan `orc plan --out` saved, the plan view says whether `orc build --plan` would still
build exactly it, and what changed since if not. To look at a `report.json` without orc,
drop it on [opencreativeruntime.com/report/](https://opencreativeruntime.com/report/): it is read in
the browser, never uploaded, and shown with the app of the orc release that wrote it. The CSV has one row per node; the JSON has the
whole model, without the outputs' content. A program that reads where a project stands should read a
[snapshot](docs/snapshot.md) instead: its format is versioned, and the report's JSON is not.

## What works and what is next

| Area | State |
| --- | --- |
| Documents, validation, typed references | Works |
| Graph expansion (per-axis assets, deliverable matrices), hashing | Works |
| `plan`, `build`, `orc.lock`, local storage, saved plans, JSON progress | Works |
| State stores: local, s3, gcs, azurerm, pg, kubernetes, http | Works |
| `placeholder` generator and judge | Works |
| Plugin runtime: install, approve, load, host functions ([design](docs/design/plugin-protocol.md)) | Works |
| Building with plugin generators: jobs, polling, resume after an interruption | Works |
| Go SDK for plugins (`sdk/`) | Works |
| The Layer plugin (`orc-plugin-layer`) | Next |
| Judging tests with plugin judges: jobs, polling, resume after an interruption | Works |
| `publish` with publisher plugins, and the built-in `core` export to `dist/` | Works |
| Storage plugins, with the local store as their cache | Works |
| Feed snapshots in `orc.lock`, `pin`, `propose` and `follow`, `publish_from`, `expires_with` | Works |
| Feed plugins, for sources such as `layer://trends` | Works |
| Creative names, `metrics import` from CSV, metrics in `report` | Works |
| Metrics plugins, and storage plugins that keep metrics | Works |
| Targets plugins | Next |
| Target specs from `orc-targets`, conforming images to them | Works |
| `lint` against target specs, `test` with cached verdicts | Works |
| Lint of video and audio durations | Works |
| Safe zones, checked by a judge | Works, given a judge that checks them |
| Modules | Planned |
| `fmt`, `split`, `merge`, `pack`, `unpack` | Works |
| `Import` and `Moved` declarations, `orc state` | Works |
| `report`: HTML, CSV and JSON | Works |

## Contributing

Issues and pull requests are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) first: format
changes start as an issue, and every commit needs a DCO sign-off (`git commit -s`). Everyone
follows the [Code of Conduct](CODE_OF_CONDUCT.md). Report security issues privately, as
[SECURITY.md](SECURITY.md) describes.

Tool versions are pinned in `mise.toml`:

```sh
mise install
go test ./...
golangci-lint run
```

## Related repositories

- `orc-starters`: project templates and agent skills that install `orc` and start a project
- `orc-plugin-*`: plugins, listed under [Available plugins](#available-plugins)
- `orc-targets`: versioned destination specs

## License

[Apache License 2.0](LICENSE). Copyright 2026 Layer AI, Inc.
