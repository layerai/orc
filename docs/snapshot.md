# Snapshots

A snapshot is a project's graph as one JSON document: every node `orc` would build, with where it
stands against the state, what the state records for it and the IDs plugins made of it. It is for
a service or tool that keeps or shows a project without its files and without running `orc`: a
dashboard of what is built, new or out of date, or a build service like Terraform Cloud's.

The state cannot answer that alone. It holds only the nodes that were built, and whether one is
still current depends on the project's YAML as it is now. A snapshot is taken from both.

## Taking one

```sh
orc snapshot > snapshot.json   # print it
orc snapshot --write           # save it beside the state
```

To keep one beside the state all the time, set `snapshot: true` in the state settings:

```yaml
state: {type: http, address: https://example.com/orc-states/frostfall, snapshot: true}
```

Then every command that saves the state (`build`, `test`, `publish`, `metrics import`, `state mv`,
`state rm`, `state import`) writes a snapshot after it, also when the command fails partway. A
command that saves nothing writes nothing, and neither do `plan` and `report`, which only read: a
plan run on a branch must not replace the snapshot of the state everyone shares. A snapshot that
cannot be written is a warning; the state is what counts.

The snapshot lives in the same store as the state, with the same settings and credentials:

| Store | The state at | Its snapshot at |
| --- | --- | --- |
| `local` | `.orc/state.json` | `.orc/state.snapshot.json` |
| `s3`, `gcs`, `azurerm` | `key: orc/frostfall.json` | `orc/frostfall.snapshot.json` |
| `pg` | row `frostfall` | row `frostfall.snapshot` |
| `kubernetes` | ConfigMap `orc-state-frostfall` | ConfigMap `orc-state-frostfall-snapshot` |
| `http` | `address` | `snapshot_address`, or else `address` + `/snapshot`, such as `/orc-states/frostfall/snapshot` |

A snapshot is written the way the state is, by compare and swap, so two writers never tear it. An
`http` server serves the snapshot address with the same conditional `GET` and `PUT` as the state. Set
`snapshot_address` when the server keeps the snapshot somewhere other than beside the state's URL:

```yaml
state:
  type: http
  address: https://example.com/environments/frostfall/state
  snapshot_address: https://example.com/environments/frostfall/snapshot
  snapshot: true
```
When two commands finish out of order, the one taken later stays: `orc` does not replace a stored
snapshot whose `generated_at` is later than its own.

## Format

`format` is 1. It changes only when a field changes meaning or goes away. New fields may appear in
any release; a reader ignores what it does not know. A reader that finds a format it does not know
should refuse the document and say which `orc` it needs.

```json
{
  "format": 1,
  "generated_at": "2026-12-16T10:04:00Z",
  "orc_version": "v0.13.0",
  "command": "build",
  "state_version": "\"8c1f…\"",
  "project": {"name": "frostfall", "locales": ["en", "de", "ja"], "axes": {"opening": ["reward", "character"]}},
  "summary": {"nodes": 42, "outputs": 20, "current": 12, "new": 3, "stale": 5, "in_flight": 0, "in_review": 0, "retired": 1, "changed": 1},
  "nodes": [
    {
      "id": "deliverable.feed_ad[meta.feed,de]",
      "kind": "deliverable",
      "name": "feed_ad",
      "axes": {"target": "meta.feed", "locale": "de"},
      "deps": ["asset.hero[de]", "copy.headline[de]"],
      "source": "deliverables/feed_ad.yaml:3",
      "hash": "sha256:…",
      "status": "stale",
      "because": ["copy.headline[de]"],
      "target": "meta.feed",
      "publisher": "ads",
      "text_fields": {"headline": "Das Fest beginnt"},
      "built": {"hash": "sha256:…", "at": "2026-12-15T09:00:00Z", "plugin": "gen",
                "outputs": [{"ref": "sha256:…", "resources": {"files": {"id": "file-9", "url": "https://…"}}}]},
      "publication": {"publisher": "ads", "name": "Frostfall Feed DE v2", "version": 2,
                      "external_id": "ad-123", "url": "https://…", "published_at": "2026-12-15T10:00:00Z", "hash": "sha256:…"},
      "versions": [{"version": 1, "name": "Frostfall Feed DE v1", "hash": "sha256:…"},
                   {"version": 2, "name": "Frostfall Feed DE v2", "hash": "sha256:…"}],
      "resources": {"ads": {"id": "ad-123"}}
    }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `generated_at` | When the snapshot was taken. A reader keeps the latest. |
| `command` | The command that took it, such as `build`, `metrics import` or `snapshot`. |
| `state_version` | The store's version of the state it was taken against, such as an ETag; empty when there was none. When the state's version has moved on, the snapshot may be out of date. |
| `project` | The project's name, locales and axes: the dimensions nodes are laid out on. |
| `summary` | Nodes counted by status. `nodes` and `outputs` leave retired ones out. |
| `nodes` | Every node in dependency order, then outputs the state still records that left the project. |

Each node:

| Field | Meaning |
| --- | --- |
| `id` | The node's address, `kind.name[axis values]`. It stays the same while its name and coordinates do, so it is the key to keep a node by across snapshots. |
| `kind` | `entity`, `material`, `copy`, `feed` or `target` for inputs; `asset` or `deliverable` for outputs. |
| `axes` | The node's coordinates, such as `locale` and each axis it is expanded over. |
| `deps` | The IDs of the nodes it is made from. |
| `source` | Where it is declared, relative to the project directory. |
| `hash` | What its output would be made from now. |
| `status` | For an output: `current`, `new` (never built), `stale` (built from something that changed), `in-flight` (a job is running), `in-review` (waiting for a person to approve it, at `built.waiting.url` once a build asked) or `retired` (left the project). For an input: `input`, or `changed` when it changed since the outputs that read it were built. |
| `because` | The changed dependencies behind a stale output. |
| `recipe`, `prompt`, `plugin`, `model` | How an asset is generated. |
| `review` | The review an asset asks for, such as `approve`. |
| `target`, `publisher`, `text_fields` | Where a deliverable goes, who publishes it, and its text in its locale. |
| `text` | A copy node's text. |
| `built` | The last build the state records: the hash it was built at, when, by which plugin, its output files and any job in flight, with `waiting` (`since`, `url`, `message`) when the job waits for a person, and `review` (`approved_at`, `by`) once they approved the outputs. It may be out of date; `status` says. |
| `publication` | Where a deliverable is published now: its creative name and version, and the publisher's ID and URL for it. `pending` means a publication is waiting for an answer. |
| `versions` | Every creative name issued to a deliverable, one per version, oldest first. |
| `resources` | What plugins made of the node, by plugin name: the ID on their service, the key they made it under, and `url`, where a person opens it, when the plugin reported an https one. An output's `resources` are what plugins made of that file. |

A snapshot reads only the graph and the state. It never reads outputs back from storage and never
calls a plugin, so it is quick to take after every command.

## Snapshot and report

`orc report` is for people: where the whole pipeline stands, with lint, tests, what `orc publish`
would do, metrics, feeds and plugins, as HTML, CSV or JSON. Its JSON follows the report and can
change with it. A snapshot is for programs: a smaller document with a versioned format.
