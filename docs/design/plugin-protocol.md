# Plugin protocol

Status: accepted. Rollout step 1, the host runtime, is implemented in `internal/plugin`.

Everything outside the core engine is a plugin: generating assets, judging them, publishing
deliverables, resolving feeds, importing metrics, supplying target specs, and storing outputs.
This document defines how `orc` finds, trusts, runs and talks to plugins.

## Decision

Plugins are **WebAssembly modules**, run in-process by the [Extism](https://extism.org) runtime on
[wazero](https://wazero.io). They talk to `orc` through Extism's calling convention with JSON
messages, and reach the outside world only through host functions that `orc` provides:
`orc_http`, `orc_store_fetch`, `orc_store_read`, `orc_store_put` and `orc_log`. A plugin declares the hosts it calls and the
credentials it needs; `orc` shows them for approval and enforces them on every call.

## Goals

- **One artifact per plugin release** that runs on every OS and CPU `orc` supports.
- **Plugins are untrusted by default.** A plugin from the community can reach only the hosts it
  declared, use only the credentials the user approved, and never read a secret.
- **Media never passes through a plugin.** Plugins decide; `orc` moves the bytes.
- **Plugins can be written in any language Extism supports**, not just Go.
- **`orc` stays one static binary**, with no cgo and no plugin processes to manage.
- **Long generations survive a crash.** A job started by one run can be picked up by the next.

Non-goals for v1: plugins reading or writing the local filesystem, plugins calling each other,
streaming responses into a plugin.

## Why WebAssembly instead of gRPC

| | gRPC plugins (Terraform style) | WebAssembly plugins |
| --- | --- | --- |
| Artifacts per release | One native binary per OS and CPU (six or more) | One `.wasm` file |
| What a plugin can do | Anything the user can: files, network, processes | Only what host functions allow |
| Secrets | The plugin process holds them | The host adds them; the plugin only names them |
| Runtime | A child process per plugin, managed by `orc` | In-process, pure Go |
| Languages | Any with gRPC support | Any with an Extism plugin SDK |

A spike measured the costs that could have ruled WebAssembly out (see [Spike
results](#spike-results)): a Go plugin is 4.5 MB, loads in 25 ms from the compilation cache, and
calls take about a millisecond. Moving 200 MB through a host function took 0.2 s.

## Runtime

- **Extism Go SDK on wazero**, with wazero's compiler (not its interpreter) and an on-disk
  compilation cache in `$XDG_CACHE_HOME/orc/compiled` (`~/.cache/orc/compiled` by default). The
  first load of a plugin version compiles it, under a second; later loads read the cache.
- **WASI is enabled with no preopened directories and no environment.** Plugins get a clock and
  random numbers, nothing else from the system.
- **Extism's built-in HTTP is disabled** by giving every plugin an empty `allowed_hosts`. It
  cannot add credentials, reads whole responses into plugin memory, and traps the plugin on a
  blocked request. `orc_http` replaces it.
- **Limits per call:** a timeout (default 60 s, configurable per plugin call type) and a memory
  cap (default 512 MB).
- Extism's Go SDKs have not tagged a release since March 2025 but are maintained; `orc` pins a
  commit. The host side is a thin layer over wazero, so vendoring or forking it is a real option
  if the project stalls.

## Packaging and installation

A plugin is published as a GitHub release of its repository with these assets:

```
plugin.wasm
plugin.wasm.sha256
```

A project names the plugin by repository and version constraint:

```yaml
plugins:
  layer: { source: layerai/orc-plugin-layer, version: "~> 0.1", config: { workspace: ws_123 } }
```

Version constraints follow Terraform: `1.2.3`, `>= 1.2`, `< 2`, `~> 1.2` (1.2.0 up to, not
including, 2.0.0), `~> 1.2.3` (up to 1.3.0), comma separated. Pre-releases are never picked by a
constraint.

While a plugin is being developed, `path` points at a local file instead of a release, relative to
`project.yaml`. Its permissions are approved and recorded the same way; its checksum is recorded
but not enforced, because the file changes as it is rebuilt. The lock records the version its
`describe` reports instead of a release version. If a rebuilt local plugin asks for more than was
approved, or reports a different version, every command stops and says to run `orc init` again.

What a plugin builds or judges is hashed with the plugin's identity and its `config`, so changing
either makes that work stale. A release is identified by its checksum; a local plugin by its
version, so rebuilding the file while iterating keeps outputs fresh until the version is bumped.

```yaml
plugins:
  draft: { path: plugins/my-plugin.wasm }
```

`orc init`:

1. Resolves the constraint to the newest matching release tag.
2. Downloads `plugin.wasm` into `~/.cache/orc/plugins/<owner>/<repo>/<version>/` and checks it
   against `plugin.wasm.sha256`.
3. Calls `describe` and checks the protocol version.
4. Shows what the plugin asks for (plugin types, hosts, credentials) and asks the user to approve
   it, unless `--yes` is given.
5. Records the version, the checksum and the approved permissions in `orc.lock`.

On every later run, `orc` verifies the cached file against the lock's checksum. When an upgrade
asks for new hosts or credentials, `orc init` asks again; a plugin can never widen its
permissions silently. A public registry can replace GitHub releases later without changing the
lock format.

Plugins and compiled code are cached in `$ORC_CACHE_DIR`, else `$XDG_CACHE_HOME/orc`, else
`~/.cache/orc`. `orc` reads releases from GitHub's API, or from `$ORC_GITHUB_API`, and sends
`$GITHUB_TOKEN` when it is set.

## Calling convention

Each plugin function is an Extism export that takes one JSON document as input and returns one
JSON document as output. On failure it returns a non-zero code and sets an error message whose
body is a JSON error:

```json
{ "code": "rate_limited", "message": "Layer is rate limiting this workspace", "retryable": true, "retry_after_ms": 5000 }
```

`retryable` tells `orc` whether running the same call again may succeed. `code` is one of a short
list (`invalid_input`, `unauthorized`, `forbidden`, `not_found`, `rate_limited`, `unavailable`,
`timeout`, `rejected`, `too_large`, `internal`), so `orc` can report errors consistently across
plugins. Host functions use the same codes: a request to a host the plugin was not approved for is
`forbidden`, returned to the plugin as an error it can handle rather than a trap.

### `describe` (every plugin)

```json
{
  "protocol": "orc-plugin/v1",
  "name": "layer",
  "version": "0.1.0",
  "types": ["storage", "generator", "judge", "publisher", "feed", "metrics", "targets"],
  "generator": {
    "recipes": ["image.*", "video.*", "audio.*", "3d.*"],
    "import": true,
    "review": true,
    "models": { "image.*": ["flux-1.1-pro", "flux-2"], "video.*": ["veo-3"] },
    "annotations": ["layer.ai"]
  },
  "judge": { "models": ["claude-opus-5-5", "gemini-3-pro"] },
  "publisher": { "targets": ["meta.*", "tiktok.*", "google.*"] },
  "feed": { "schemes": ["layer://"] },
  "metrics": { "settle_days": 7, "custom": { "arpdau": { "additive": false } } },
  "storage": { "metrics": true },
  "permissions": {
    "hosts": ["api.layer.ai", "*.storage.googleapis.com"],
    "credentials": [{ "name": "layer", "description": "A Layer API key for the workspace", "header": "Authorization", "prefix": "Bearer " }]
  },
  "config": { "type": "object", "properties": { "workspace": { "type": "string" } }, "required": ["workspace"] }
}
```

`config` is a JSON Schema for the plugin's `config` block in `project.yaml`, which `orc validate`
checks. Config is for settings, never secrets: plugins can read their config.

`orc validate` also uses `describe` to check routes: a route that sends `video.lip_sync` to a
plugin whose recipes do not cover it is an error. `generator.models` is optional and maps recipe
patterns, matched like routes, to the models the generator serves for them. A route that names a
model the plugin does not list for the recipe is a warning, not an error: a plugin may accept
models it does not list, such as a trained model's ID. A recipe with no list is not checked.

## Plugin types

Function names are prefixed by type. A plugin implements the functions of every type it lists.

### Generator

| Function | Input | Output |
| --- | --- | --- |
| `generator_submit` | recipe, model, prompt, params, axes, inputs (entity refs and prompts, copy text, store refs of upstream outputs) | `{ "job": "..." }`, or `{ "outputs": [...] }` when the result is immediate |
| `generator_poll` | job | `{ "state": "running", "progress": 0.4 }`, `{ "state": "waiting", "input": { "url", "message" } }`, `{ "state": "done", "outputs": [...] }` or an error |
| `generator_cancel` | job | `{}` |
| `generator_import` | the request `generator_submit` would get, and `id`: the service's ID of something the generator already made | like `generator_submit`: `{ "outputs": [...] }`, or `{ "job": "..." }` to poll with `generator_poll` |

An output is `{ "url": "...", "media_type": "image/png" }` or `{ "ref": "sha256:..." }`. For a
URL, `orc` downloads the file into the storage itself, within the plugin's approved hosts. A ref
must already be in the store: from `orc_store_fetch`, or from `orc_store_put` for a file the plugin
made itself.

`model` is the model the project's generate route for the recipe names, or absent when it names none.
`orc` does not interpret it: the generator maps it to a model it serves, or fails the call with
`invalid_input` when it serves no such model.

`annotations` are the asset's annotations whose keys start with a domain the generator's `describe`
lists under `generator.annotations` (`fal.ai/model` for `fal.ai`), or absent when there are none.
`orc init` records the domains in `orc.lock`, and an asset's hash covers only the annotations in
the domains of the plugin its recipe is routed to. A generator decides what its annotations mean;
the convention for a model annotation is that it overrides the route's `model` for that asset.

Each input carries its node and kind. Files arrive as store references (`refs`, and `views` for an
entity's named views), which a plugin can upload with `orc_http`'s `body_ref` without reading
them. `files` describes each of them with its `size` and `media_type`, which upload APIs ask for
before the content is sent. The media type comes from the local file's extension, or else from
the content's first bytes. Entities also carry `entity_type`, `prompt` and `palette`; copy carries `text`.

`orc` records a submitted job in the state (`"job": { "id", "submitted_at" }`) before polling, so a
run that crashes or is interrupted resumes the job instead of paying for it twice; `orc plan`
lists it as `resume`. If the node's inputs changed in the meantime, `orc` cancels the old job and
submits a new one. A poll error coded `rejected`, `invalid_input` or `not_found` means the job is over
without outputs (refused, failed or unknown to the generator): `orc` removes it from the state, so the
next build submits it again. Any other poll error keeps the job recorded, for the next build to resume. Polls start two seconds apart and double up to fifteen, unless the plugin
returns `poll_after_ms`; a job that runs past `--job-timeout` (thirty minutes by default) stays recorded for the next build.
Errors marked `retryable` are retried three times, honoring `retry_after_ms`.

Each call runs in a fresh instance, so a generator keeps nothing between calls: whatever `poll`
needs must be in the job ID or with the service the plugin calls.

`generator_import` adopts what a project made on the service before it used `orc`. An `Import`
document, or `orc state import`, names the asset and the service's ID; `orc` sends the request the
asset would be generated with, so the generator can check the two fit, and stores the outputs it
returns as the asset's, at the asset's hash. A generator that imports sets `generator.import: true`
in `describe` (the Go SDK sets it for a generator that implements `Importer`), and `orc validate`
refuses an import routed to one that does not. Report the ID as the asset's resource to have it
passed back in later requests.

A generator whose service runs reviews sets `generator.review: true` in `describe`. For an asset
with `review: approve`, the request carries `"review": { "mode": "approve" }`: the generator
generates as usual, then, instead of reporting the job done, reports it `waiting`, with
`input.url`, a link where a person approves the files or makes others, and `input.message`, what
to do there. `orc` shows both, records them in the job with `waiting_since`, and polls at
`poll_after_ms` without blocking the rest of the build. When the person approves, the generator
reports the job `done` with the approved files and, optionally, `reviewed_by`, an opaque name for
who approved them, which `orc` records. A generator that returns outputs at once for a request
with a review gets a second request to review those files. With `review.outputs` set (each a
`file`, as in `files`), the asset is already built: the generator reviews those files and must not
generate. Several jobs may wait on the same link, such as one session that reviews a video and a
playable together. See the [reviews design](reviews.md).

### Judge

| Function | Input | Output |
| --- | --- | --- |
| `judge_submit` | the case: model, test (name, type or assert, hash), the entity it checks against with its files as store refs, the output's files as store refs with their text, and the target's spec | `{ "verdict": { "pass": true, "score": 0.92, "reasons": ["..."] } }`, or `{ "job": "..." }` |
| `judge_poll` | job | `{ "state": "running" }`, `{ "state": "done", "verdict": {...} }` or an error |
| `judge_cancel` | job | `{}` |

`model` is the model `routes.judge` names, or absent when it names none; like a generator's, it is
opaque to `orc`. A judge may list the models it serves in `describe` (`judge.models`), and a
`routes.judge` model it does not list is a warning.

Judging is a job, like generation: a model call that takes time and money. `orc test` submits
every case it has to judge, records each job in the state, and then polls them, so an interrupted run
resumes its jobs instead of paying for them twice, and a service can work on many cases at once.
Before judging with a plugin, `orc test` says how many cases it will send and asks; `-y` skips the
question.

A case is one test applied to one built deliverable its selector matches. The engine keeps each
verdict in the state under a hash of the test, the output and the judge, and judges a case again only
when one of them changes. The test's own `hash` changes when its type, assertion or entity changes,
so a judge that keeps its own copy of a test, such as a scoring rule, knows when to update it. The
target's spec lets a judge check what lint cannot, such as whether text and logos sit inside the safe
zone. Placeholder stand-ins are never sent to a judge plugin: a case whose files are all stand-ins
is skipped, and stand-in files are left out of the rest.

### Publisher

| Function | Input | Output |
| --- | --- | --- |
| `publisher_publish` | deliverable ID and hash, `creative_name` and `version`, the deliverable's name, axes, labels, the target's spec, the built files as store refs, the text by field, and `previous`: the version this publisher published before | `{ "published": { "external_id": "...", "url": "...", "name": "..." } }`, or `{ "job": "..." }` |
| `publisher_poll` | job | `{ "state": "running" }`, `{ "state": "done", "published": {...} }` or an error |
| `publisher_retire` | deliverable ID, external ID | `{}` |

The creative name is the join key for [metrics](metrics.md): `orc` generates it from the project's
naming convention, with the instance's version, and a publisher uses it as the creative's name on
the destination, since MMPs report metrics by name. A publisher whose destination shows another
name, such as the creative name with a code appended, reports it as `published.name`: `orc` keeps
it as an alias of the issued name, so metrics that report it match, and asks metrics plugins about
both.

Publishing is a job, since a destination may review what it gets before it goes live. `orc publish`
ships a deliverable instance only when it is ready: its build is current, lint finds no error in it,
and every test that selects it has been judged and passed. A publisher plugin never gets a
placeholder's stand-ins. Where each instance was published is kept in the state with the hash it
was published at, so a run publishes only what changed. A changed instance goes to its publisher
again with `previous`, which the publisher replaces: in place, or by retiring it once the new
version is out. An instance that left the project is retired, and one that moved to another
publisher is retired from the old one once the new one has it. Before calling a plugin, `orc
publish` shows its plan and asks; `-y` skips the question.

The engine's own publisher, `core`, takes every deliverable no route sends elsewhere: it exports the
files and a manifest with the join key, target and text to `dist/` in the project, for upload by
hand. A deliverable whose `publish_from` feed value has not come yet is held back, and never
reaches a publisher before it does. One whose `expires_with` feed value has passed is retired, and
is not published again.

### Feed

| Function | Input | Output |
| --- | --- | --- |
| `feed_resolve` | `{ "feed", "source", "previous" }`: the feed's name, its source URI, and the hash of the pinned snapshot | the snapshot, as any JSON value |

`orc` pins the snapshot in `orc.lock` with the hash of its canonical form. A different snapshot is
a feed change, handled by the feed's `on_change` policy. A snapshot of items is a list of objects
with an `id` each, so `feed.trends#8a1f` can select one. The engine resolves `http(s)://` and
`file://` sources itself, with the same request. orc loads a feed plugin only when one of its
feeds is fetched, so commands that find every snapshot pinned run without it. A plugin that
cannot be loaded or fails is a failed refresh: the pinned snapshot stays, with a warning, and a
feed with none is an error.

### Metrics

| Function | Input | Output |
| --- | --- | --- |
| `metrics_fetch` | `{ "names", "period": { "start", "end" } }`: the creative names routed to the plugin, and the period to fetch | `{ "rows": [...] }`, each with a `name`, a `period`, an optional `cohort` and `external_id`, `dimensions` and `metrics` |

```json
"metrics": { "settle_days": 7, "custom": { "sessions_per_user": { "additive": false } } }
```

`routes.metrics` sends targets to metrics plugins; `orc metrics import` calls them, never a build.
Each plugin is asked about the names issued for the targets routed to it, and the aliases its
publishers reported. The period ends at the import; it starts where the plugin's last import ended
less `settle_days`, for numbers that change after the fact, or, on the first import, on the day the
first of its names was issued; `--since` overrides both. `custom` declares the plugin's own metrics
as additive or not; the standard ones are known. `orc` matches rows to deliverable instances by
name, and a row that matches nothing is kept and counted. A plugin that fails leaves its last
import as it was, so the next import asks again. [Metrics](metrics.md) has the row format, the
standard vocabulary and the matching rules.

### Targets

| Function | Input | Output |
| --- | --- | --- |
| `targets_list` | `{}` | target specs in the `orc-targets/v1` format |

### Storage

A storage plugin keeps outputs, but bytes never pass through the plugin. The plugin tells `orc` where
to send and fetch them, and `orc` streams the data itself:

| Function | Input | Output |
| --- | --- | --- |
| `storage_has` | `{ "files": [{ "ref", "id" }] }` | `{ "files": [{ "ref", "size", "media_type", "id" }] }` for the files the storage holds; the rest are left out |
| `storage_put_url` | `{ "ref", "size", "media_type" }` | `{ "url", "method", "headers", "credential", "id" }` for an upload `orc` performs, with the file as the body; `id` is the file's ID on the storage |
| `storage_get_url` | `{ "ref", "id" }` | `{ "url", "headers", "credential" }` for a download `orc` performs; `not_found` for a file the storage does not hold |

`id` is the storage's ID for a file, kept in the state as a [resource](#resources) of the ref:
`orc` records the one `storage_put_url` returns once the upload succeeds, and passes it back on
every later call. A file `storage_has` leaves out loses its ID, and the next build uploads it again.

`orc` makes these requests itself, under the same rules as `orc_http`: the host must be among the
plugin's approved hosts, redirects too, and `credential`, when set, names an approved credential
`orc` adds as its header or query parameter. `method` defaults to `PUT`. The upload is sent with its exact
`Content-Length`, and any 2xx answer is success. `orc` hashes every download and refuses one whose
bytes are not the ref it asked for, so a plugin cannot swap an output.

`orc` keeps the local store as a cache in front of a storage plugin. An output is written there
first, then uploaded unless `storage_has` says the storage holds it already; a read is served from
the cache, downloading into it what is missing, so each machine downloads a file once. Only the
storage counts for `storage_has`: a file that is only in one machine's cache is not built for
anyone else. `orc` loads the storage plugin the first time a command reads or writes an output, so
`plan` and `validate` work without it.

The local storage is built into `orc`. The state, which records what each output was built from,
is not storage's concern: `orc` keeps it in a state store it builds in (local, S3, GCS, Azure
Blob, Postgres, Kubernetes or HTTP), never in a plugin, because a store that loses or tears a
write loses what everyone built.

A storage plugin that declares `"metrics": true` also stores [metrics](metrics.md):

| Function | Input | Output |
| --- | --- | --- |
| `storage_metrics_import` | one import: `source`, `period`, `measured_at`, `custom`, and `rows`, each a metrics row with its `key` and its `match` (`deliverable`, `version`, `hash` and the issued `name`), or no match | `{ "id": "..." }`; a row replaces the stored row of the same source and `key` |
| `storage_metrics_query` | `period`, optional `deliverables` and `dimensions` filters, `group_by` (`deliverable`, `version` or dimensions) and optional `metrics` | `{ "groups": [{ "key", "rows", "metrics" }], "rows", "unmatched" }` |

A storage that keeps metrics aggregates as `orc` does: it sums additive metrics, recomputes ratios
from their parts or leaves them out, and never sums a metric an import's `custom` declares not
additive. `orc report` asks it for the period's metrics by deliverable and version.

Without it, `orc` stores metrics as immutable blobs in the storage, indexed in the state, and
aggregates them itself.

## Resources

A plugin never relies on its service to store ORC's names or keys for it. When it makes something
on its service for a thing `orc` knows, it reports the ID, and `orc` passes the ID back whenever
that thing is in a later request. A reference set made for an entity, a file uploaded for a stored
output, an asset made for a deliverable: each is a resource.

```json
"resources": [
  { "of": "entity.yeti", "key": "3f2a9c01b7de", "id": "44444444-...", "url": "https://app.example.com/sets/44444444-..." },
  { "of": "sha256:ab12...", "id": "22222222-..." }
]
```

- **Reporting.** `generator_submit`, `generator_poll`, `judge_submit`, `judge_poll`,
  `publisher_publish` and `publisher_poll` may answer with `resources`. `of` names the thing: a
  node of the request (the node built, judged or published, and the nodes it is made from) or a
  stored file, `sha256:<hex>`. A report about anything else, or one without an `id`, fails the
  call and nothing of it is recorded. The storage reports a file's ID in `storage_put_url`'s `id`.
- **Reporting with an error.** A call that fails after the plugin made something reports it in the
  error's own `resources`, under the same rules, so the next call gets it back instead of making it
  again: a reference set made before the run it is for was refused, for example. An `orc` that does
  not know the field ignores it.
- **Keeping.** `orc` keeps resources in the state under the thing and the plugin's name in
  `project.yaml`, so a plugin only ever sees its own. They are in no hash: losing them rebuilds
  nothing. They leave the state with the node they belong to.
- **`url`**, optional, is where a person opens the resource on the service: the file, the reference
  set, the generation run. `orc` keeps it beside the ID, never reads it, and shows it as a link in
  reports and snapshots. It keeps only an absolute `https:` URL with a host and drops anything
  else, so a link can never run a script or open a local file. A new report of the resource
  replaces its URL with the ID.
- **Passing back.** Every input carries `resource: { "key", "id", "url" }` when the plugin reported one
  for its node, every file in `files` its `id`, a judged entity its `resource`.
- **`key`** is the plugin's own version of the thing, which `orc` keeps and never reads. A plugin
  that would now make the resource differently (the entity's images changed) compares keys and
  makes a new one; a change it does not care about (the entity's prompt) keeps the old one.
- **Stale IDs.** An ID can go stale: the resource was deleted on the service, or the plugin's
  config now points at another account. The plugin makes the resource again and reports the new
  ID, which replaces the old one. Two builds that make the same resource at once end with two, and
  the last report wins: the cost of not asking the service to deduplicate.

## Host functions

| Function | What it does |
| --- | --- |
| `orc_http` | Makes an HTTP request for the plugin. The URL's host must be in the plugin's approved hosts. `credential` names an approved credential, which `orc` resolves and adds as a header or query parameter; the plugin never sees it. The body can be inline or `body_ref`, a store reference `orc` streams from the storage, so a plugin can upload an output without reading it. `multipart` sends a `multipart/form-data` body instead: `fields` of text and `files`, each a `field`, `filename`, `ref` and optional `media_type`, streamed from the storage with an exact `Content-Length`. Send one of `body`, `body_ref` and `multipart`. Responses are capped (default 8 MB) and returned inline. |
| `orc_store_fetch` | Downloads a URL straight into the storage and returns its ref. Same host and credential rules as `orc_http`. |
| `orc_store_read` | Returns a stored file's content (`{ "ref" }` in, `{ "data", "size" }` out), for a plugin that works on a file itself, such as drawing text onto an input image, instead of sending it to a service. Files over 64 MB fail with `too_large`. It needs no approval: a plugin can already send any stored file to its approved hosts with `body_ref`. |
| `orc_store_put` | Stores content the plugin made (`{ "data" }` in, up to 64 MB) and returns its `ref` and `size`, for the plugin to return as an output. |
| `orc_log` | Writes a line to `orc`'s output, with a level, prefixed with the plugin's name. |

A plugin that imports a host function its `orc` lacks, because it was built for a newer one, fails
to load with an error naming the function and saying to upgrade `orc`. `orc_store_read` and
`orc_store_put` arrived in `orc` 0.12.

A credential's `header` and `prefix` say how `orc` sends it; without them it goes as
`Authorization: Bearer <secret>`. A service that takes its key in the URL gets a credential with
`query`, the parameter's name, such as `{ "name": "sensortower", "query": "auth_token" }`: `orc`
sets that parameter on each request that names the credential, replacing any value the plugin put
there, and removes the secret from any error it returns. `query` and `header` cannot both be set,
and changing how a credential is sent needs approving again. Credentials resolve from the environment (`ORC_CREDENTIAL_LAYER`
for a credential named `layer`) or from `~/.config/orc/credentials.yaml`:

```yaml
credentials:
  layer: sk-...
```

A credential the user has not provided fails the call with `unauthorized`, naming the variable to
set. Redirects are followed only within the approved hosts.

## Developing a plugin

`orc plugin describe <file.wasm>` prints what a plugin file says it is, without installing it.
With the plugin in a project (`path:` while developing), `orc init` approves it and
`orc plugin call <name> <function> [json]` calls one function with the approved permissions.
`orc plugin list` shows each installed plugin and what it was approved for. The engine's own test
plugin, `testdata/plugins/testplugin`, exercises every host function.

## Concurrency

Plugin instances are cheap (about a millisecond), so `orc` gives each call its own instance from
one compiled plugin and runs calls in parallel up to a limit (`--parallelism`, default 8). A
plugin never has to handle two calls at once.

## Versioning

`describe` returns the protocol version the plugin speaks. `orc` supports a range of protocol
versions and refuses a plugin outside it with an error naming the versions it accepts. Within
`orc-plugin/v1`, fields are only added, never removed or changed in meaning; plugins and `orc`
ignore fields they do not know.

## Plugin SDKs

- **Go:** `github.com/layerai/orc/sdk`, its own module in this repository's `sdk/` directory. A
  plugin calls `sdk.Register` with its description and a `Generator` (other types follow), and the
  SDK exports the protocol's functions, converts JSON, reports errors in the protocol's format,
  and wraps the host functions (`sdk.HTTP`, `sdk.JSON`, `sdk.StoreFetch`, `sdk.StoreRead`, `sdk.StorePut`, `sdk.Log`,
  `sdk.Config`). `testdata/plugins/testgenerator` is a complete generator written with it.
  `describe` runs with the plugin's config, so a plugin can set `Plugin.Describe` to adjust its
  description from it, such as asking for the host of a server the project configures. `orc init`
  shows that host for approval, and every later run describes the plugin again and stops when the
  config asks for a host that was not approved.
- **Other languages:** the message types are published as JSON Schemas in `schema/plugin/v1/`,
  and any Extism plugin SDK can call the host functions directly.
- `orc plugin test <file.wasm>` runs a conformance suite against a plugin: `describe` is valid,
  declared functions exist, errors are well formed.

## Rollout

1. Host runtime in `orc`: loading, compilation cache, `describe`, permissions in the lock,
   `orc_http`, `orc_store_fetch`, `orc_log`, and a test plugin built by the tests. **Done.**
2. Generator type end to end, and the Go SDK. **Done.**
3. `orc-plugin-layer` as the first real plugin: storage and generator.
4. Judge. **Done.**
5. The remaining types: publisher, feed, metrics, targets.
6. Conformance suite, and the JSON Schemas for other languages.

## Open questions

1. **Hosting the compilation cache in CI.** A cold compile is under a second per plugin; caching
   `~/.cache/orc` between CI runs is probably enough.
2. **Signing.** Checksums in the lock catch tampering after install, but not a compromised
   release. Sigstore signing of `plugin.wasm` is the likely answer.
3. **TinyGo.** Extism says TinyGo plugins are up to five times smaller. Worth measuring before
   recommending a toolchain to plugin authors.

## Spike results

Extism Go SDK at commit `4e78694` (wazero v1.12.0), a generator plugin built with the standard Go
toolchain, on Apple Silicon:

| Measure | Result |
| --- | --- |
| Plugin size | 4.5 MB |
| Compile, empty cache | 0.74 s |
| Compile, warm cache, new process | 0.025 s |
| New instance | 0.001 s |
| Small call | under 3 ms |
| 20 MB into plugin memory | 0.16 s |
| 200 MB through a host function, never in plugin memory | 0.20 s |
| Credential added by the host | the plugin never saw it |
| Request to a host outside the allowlist | refused; the instance stayed usable |
| Runaway plugin with a 2 s timeout | stopped at 2.001 s |
| 8 instances in parallel | no failures |

An earlier proof of concept used wazero's interpreter instead of its compiler: loading was fast,
but moving 20 MB through the plugin took 18 s. The compiler with a cache is the right setting.
