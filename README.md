# ORC: Open Runtime for Creatives

[![ci](https://github.com/layerai/orc/actions/workflows/ci.yml/badge.svg)](https://github.com/layerai/orc/actions/workflows/ci.yml)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

`orc` builds creative projects described in YAML. A project lists its identities (a brand, a
character, a product), its copy, the assets it makes and the deliverables it ships to each
destination. `orc plan` shows what changed since the last build; `orc build` builds only that and
records what was built from what in the backend's state.

ORC is to creative production what Terraform is to infrastructure: a declarative project, a plan
before every change, a state that records the result, and plugins for everything outside the core.

> Status: early. The format and the engine change without notice until `orc/v1` is
> frozen.

## Quickstart

Install with Homebrew on macOS or Linux:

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
```

The example routes every recipe to the built-in `placeholder` provider, which makes stand-in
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
| `Project` | The root: plugins, backend, routes, locales, declared variant axes and the pinned target specs |
| `Entity` | An identity every generation must stay consistent with: character, object, scene, animation, general or brand |
| `Material` | Raw files specific assets consume, such as gameplay captures |
| `Copy` | Text in every locale it exists in |
| `Feed` | An external source that changes on its own; builds use a pinned snapshot |
| `Asset` | An intermediate output, made once and reused; `recipe` names a task, never a model |
| `Deliverable` | What ships; a `matrix` expands into one output per target, locale and axis value, and `text` maps the target's text fields to copy |
| `Test` | A model-judged assertion over deliverables: `brand`, `policy`, or a free-text `assert`, scoped by a `selector` |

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

## How it decides what to build

Every node's hash covers its own fields, the files it reads, the plugin that builds it, and the
hashes of everything it depends on. `orc plan` compares those hashes with the state:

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
  permissions you approved, and the release of target specs it builds against. It changes when
  the project's dependencies change, and is reviewed like any other change.
- **The state**, in the backend: every node's hash, the outputs it produced, the provider jobs in
  flight and the verdict of every test case. It changes on every build.

The backend stores the state together with the outputs it points to, so whoever builds against a
backend sees what everyone else built there, as with a Terraform backend. The default backend is
`local`: outputs under `.orc/store` and the state in `.orc/state.json`, both ignored by git.

Builders can share a backend without a lock held for the whole build. The state is saved after
every node, naming the version it was read at; when someone else saved in between, `orc` reads the
newer state, applies its own changes to it, record by record, and saves again. Two builds of
different nodes keep both; for the same node, the last save wins.

A lock written by an earlier `orc` also holds the build records. The first command that opens the
project moves them into the backend's state and rewrites the lock without them.

## Plugins

Everything outside the core is a plugin: a WebAssembly module, run in a sandbox, that reaches the
outside world only through `orc`. A project declares its plugins and routes work to them:

```yaml
plugins:
  layer: { source: layerai/orc-plugin-layer, version: "~> 0.1" }
routes:
  build:
    "image.*": layer
```

`orc init` installs each plugin and shows what it asks for: the hosts it may call and the
credentials it needs. Once you approve, `orc.lock` records the plugin's version, checksum and
permissions, and `orc` enforces them on every call. A plugin never sees a credential: `orc` adds it
to the plugin's requests itself. Credentials come from `ORC_CREDENTIAL_<NAME>` or
`~/.config/orc/credentials.yaml`. See the [plugin protocol](docs/design/plugin-protocol.md).

Generation runs as jobs: `orc build` submits each asset to its provider, records the job in
the state, and polls until it is done, so an interrupted build resumes its jobs instead of paying
for them again. To write a plugin in Go, use the SDK in [`sdk/`](sdk)
(`go get github.com/layerai/orc/sdk@latest`, released with tags `sdk/vX.Y.Z`); a complete example is
[`testdata/plugins/testprovider`](testdata/plugins/testprovider).

## Targets

Every deliverable ships to a target, such as `meta.reels`, and every target has a spec in the
[`orc-targets/v1`](https://github.com/layerai/orc-targets) format: the media it takes, its aspect
ratios and size, file size and text limits. A project pins a release of the specs:

```yaml
targets: { version: 0.3.0 }   # source defaults to layerai/orc-targets
```

`orc` downloads the release once into its cache (`$ORC_CACHE_DIR`, or the user cache directory),
and `orc build` records its digest in `orc.lock`; a release that changes after that is refused. Any
`orc-targets/v1` file in the project adds a spec, or overrides the release's spec with the same
`id`.

When a deliverable is built, its files are conformed to the target: PNG and JPEG images are scaled
and center-cropped to the target's size, or cropped to its nearest aspect ratio. Other files pass
through unchanged; reshaping video and audio is work for a provider recipe.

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
value (`{ channel: paid }`, `{ target: meta.reels }`). The plugin `routes.judge` names gives each
case a verdict, and the state keeps it, so a case is judged again only when the test, the output
or the judge changes.

## What works and what is next

| Area | State |
| --- | --- |
| Documents, validation, typed references | Works |
| Graph expansion (per-axis assets, deliverable matrices), hashing | Works |
| `plan`, `build`, `orc.lock`, the state, local backend | Works |
| `placeholder` provider and judge | Works |
| Plugin runtime: install, approve, load, host functions ([design](docs/design/plugin-protocol.md)) | Works |
| Building with plugin providers: jobs, polling, resume after an interruption | Works |
| Go SDK for plugins (`sdk/`) | Works |
| The Layer plugin (`orc-plugin-layer`) | Next |
| Publishers, judges, feeds, results, targets and backend plugins | Planned |
| Target specs from `orc-targets`, conforming images to them | Works |
| `lint` against target specs, `test` with cached verdicts | Works |
| Lint of video and audio durations | Works |
| Safe zones, checked by a judge | Planned |
| Feed snapshots and change policies | Planned |
| Modules | Planned |
| `fmt`, `split`, `merge` | Works |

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
- `orc-plugin-layer`: the Layer plugin
- `orc-targets`: versioned destination specs

## License

[Apache License 2.0](LICENSE). Copyright 2026 Layer AI, Inc.
