# Metrics

Status: accepted. Rollout steps 2 and 3, names, CSV import and the plugin protocol, are implemented
in `internal/naming`, `internal/metrics` and the Go SDK.

A metric is a number measured about a published deliverable: an ad's spend, installs and ROAS, a
store tile's conversion rate, a score from a study. Metrics come into `orc` by import only. `orc`
publishes deliverables; it never pushes metrics anywhere.

This document defines how `orc` names what it publishes so metrics can be matched back, the shape
of a metrics row, how metrics are imported and stored, and how a storage plugin can understand them.

## Goals

- **Match metrics the way the industry does.** Mobile studios get metrics from an MMP (AppsFlyer,
  Singular, Adjust), which reports by creative name, not by an ID `orc` could stamp. `orc` owns
  the name, so the name is the join key.
- **Tell versions apart.** v1 and v2 of a deliverable instance must never share a name, or their
  metrics cannot be compared.
- **Any granularity.** A row covers a period, from an hour to a month, and cohort metrics such as
  `roas_d7` carry the cohort they belong to.
- **Re-imports are safe.** MMP numbers settle over days. Importing the same rows again replaces
  them, never double counts them.
- **The engine stays generic.** MMPs, ad networks and analytics tools are plugins. Core knows a
  small standard vocabulary, not any vendor.
- **Smart storage can do more.** A storage plugin that understands metrics (Layer, with ClickHouse) can
  store and aggregate them; any other storage still works.

Non-goals for the first version: acting on metrics (pausing a losing variant, weighting a matrix)
and feeding metrics into builds. Both come later and build on this.

## Creative names

`orc` generates every published instance's creative name from a naming convention in
`project.yaml`: an ordered list of fields and a separator. There is no templating.

```yaml
naming:
  separator: "_"
  fields: [project.labels.code, deliverable, target.network, locale, axes.opening, version]
  networks:
    applovin: { fields: [project.labels.code, deliverable, locale, axes.opening, version] }
```

`ua_video[meta.reels,en,reward]`, at its third published version, is then
`ff_ua_video_meta_en_reward_v3`. Without a convention, a name is the deliverable and its axis
values in matrix order: `ua_video_meta_reels_en_reward_v3`.

| Field | Value |
| --- | --- |
| `project`, `project.labels.<label>` | the project's name, or one of its labels |
| `deliverable` | the deliverable's name |
| `target`, `target.network`, `target.placement` | the target, or one part of it |
| `locale` | the instance's locale |
| `axes.<axis>` | the instance's value on an axis |
| `labels.<label>` | a label of the deliverable |
| `version` | `v` and the instance's version |

- **Version.** Each deliverable instance has a version counter: v1 when first published, and one
  more each time a changed hash is published. An instance that comes back at a hash it was
  published at before is the same creative, and keeps that version. The version is always in the
  name: `orc` appends it when the convention does not place it.
- **Per-network overrides.** `networks.<network>` replaces `fields` or `separator` for targets on
  that network, since networks differ in what they accept.
- **Characters.** Values are lowercased, and every run of characters other than a-z and 0-9
  becomes the separator, so a name holds nothing a network might refuse. A value that is empty,
  such as a label the deliverable does not have, is left out.
- **Checks.** `orc publish` holds back an instance whose name is longer than its target's
  `name.max_length`, in the target spec, or whose name another instance shares, or was issued to
  something else; `orc validate` warns about the first two ahead of time.
- **Issued names.** On publish, `orc` records each name in the state with the instance and the
  hash it was published at. Names stay in the state after an instance is retired, so late metrics
  still match. A name is never issued twice.
- **Where names go.** The publish request carries the name, and a publisher uses it as the
  creative's name on the destination. The `core` publisher names the files it exports for hand
  upload with it.

Changing the convention changes no hash and rebuilds nothing. New names apply to what is
published next; metrics for names already issued still match through the state.

## Metrics rows

A metrics plugin, or a CSV file, returns rows:

```json
{
  "name": "ff_ua_video_meta_en_reward_v3",
  "external_id": "120210000000001",
  "period": { "start": "2026-12-14T00:00:00Z", "end": "2026-12-15T00:00:00Z" },
  "cohort": "2026-12-14",
  "dimensions": { "network": "meta", "campaign": "winter_ua", "country": "US", "platform": "ios" },
  "metrics": { "impressions": 48210, "installs": 312, "spend": 401.5, "roas_d7": 0.42 }
}
```

- **`name`** is the creative name. `external_id` is optional, for sources that report the
  destination's ID as well.
- **`period`** is any half-open interval. A day is the common case, not a limit.
- **`cohort`** is optional: the install date a cohort metric belongs to.
- **`dimensions`** split the rows further. **`metrics`** are numbers.

The import adds `measured_at`, when the source was read.

### Standard vocabulary

Plugins use these names when they apply, so every storage and report understands them. Any other
name is allowed and is passed through.

| Kind | Names |
| --- | --- |
| Dimensions | `network`, `campaign`, `ad_set`, `ad`, `country`, `platform` |
| Additive metrics | `impressions`, `clicks`, `spend`, `installs`, `revenue` |
| Ratio metrics | `ctr`, `cpi`, `ipm` |
| Cohort metrics | `<metric>_d<days>`, such as `roas_d7`, `revenue_d30`, `retention_d1` |

Additive metrics can be summed across rows, and so can a cohort metric whose base is additive
(`revenue_d7`). Ratios cannot: `orc` recomputes a ratio from its parts where it can (`ctr`, `cpi`,
`ipm`, `cpm`, and `roas_d<n>` from `revenue_d<n>` and `spend`) and otherwise does not aggregate it
(`retention_d1`). Any other metric is summed, unless a plugin declares it not additive in
`describe`.

### Matching

`orc` matches a row's name to an issued name exactly, ignoring case and surrounding whitespace.
A match gives the row its deliverable instance, version and hash. A row that matches nothing is
kept but counted as unmatched, and the import reports the count, not each row: MMP exports carry
every creative in the account, most of them made without `orc`.

Some destinations change the name they are given: Layer appends its export's code to each ad's
name so a retried create finds the ad. A publisher reports the name the destination shows as
`published.name`, and `orc` records it as an alias of the issued name, for the same instance and
version. A row that reports the alias matches, and metrics plugins are asked about both names.
`orc` itself never guesses at a destination's renaming.

## Importing

```yaml
routes:
  metrics:
    "meta.*": appsflyer
    "tiktok.*": appsflyer
    "applovin.*": singular
```

`routes.metrics` maps target patterns to metrics plugins, like the other routes. `orc metrics
import` asks each routed plugin for the rows of the names it covers:

```
orc metrics import [--since 2026-12-01] [--source appsflyer]
orc metrics import --csv metrics.csv
```

Import is its own command, never part of `build` or `publish`, so a build never waits on an MMP.
Each plugin declares a settle window in `describe`, `metrics.settle_days` (7 for AppsFlyer's
cohort metrics). Each import fetches from the last import's end minus the settle window, so
numbers that changed since are read again. `--since` fetches from an earlier date.

The key of a row is its source, name, period, cohort and dimensions. Importing a row with the
same key replaces the old one, with the newer `measured_at`.

CSV import is built into `orc`, in `orc`'s own column format: `name`; `date` for a day, or
`period_start` and `period_end`; optional `cohort` and `external_id`; then a `dim.` column per
dimension and one column per metric. Its source is `csv` unless `--source` names another. It
serves one-off data and tests. Vendor formats belong in plugins.

## Storage

Metrics are not outputs, so they do not go through the content-addressed store as files a build
reads. Where they go depends on the storage.

### Storage that keeps metrics

A storage plugin declares the capability in `describe`:

```json
"storage": { "metrics": true }
```

`orc` then hands it each import as typed rows, and asks it questions instead of reading rows back:

| Function | Input | Output |
| --- | --- | --- |
| `storage_metrics_import` | one import: its source, period, `measured_at`, declared custom metrics, and its rows, each with its key and matched instance, version and hash | `{ "id": "..." }` |
| `storage_metrics_query` | a period, filters (deliverables, dimensions), a group-by (deliverable, version, dimensions), and metrics | aggregated groups, with the counts of rows and unmatched rows |

Each import is one record the storage can list. A row replaces a stored row of the same source and
key, as in blob storage, so imports that overlap through the settle window never count a row
twice. The state still records each source's last import, so the next one knows where to start. A storage plugin that recognizes the standard vocabulary can load the
rows into its own campaign tables; anything else goes into a generic metrics table. `orc` never
needs to know which happened.

For Layer this follows its campaign results importer: an import is a results import record, and
queries aggregate in ClickHouse, which honors the additive flag on each metric.

### Any other storage

Without the capability, `orc` keeps each import as an immutable JSON blob in the storage,
addressed by its hash, one per source and month of the period it covers. The state indexes the
blobs: source, month, hash and `measured_at`. A re-import writes a new blob and points the index
at it, so history is never rewritten, like commits in git. `orc` reads the blobs it needs and
aggregates them itself.

Either way, everything above storage works the same: matching, `orc report`, and what later acts
on metrics.

## Reporting

`orc report` shows metrics next to each deliverable instance it already lists: the standard
metrics, summed or recomputed over a period (`--since`, default the last 7 days), per version.
Two versions of an instance are shown side by side, which is the comparison names were made
for. How many rows of the period name no creative `orc` published is shown once, at the end.

## Plugins

- **Metrics plugin:** `metrics_fetch` takes the names the route gives it, a period and the
  plugin's config, and returns rows. It declares its settle window and any metric of its own.
- **AppsFlyer** first, then **Singular**, each in its own repository like `orc-plugin-layer`.
- **Layer** declares the storage metrics capability. It can also be a metrics plugin for the
  campaigns it runs, since it reads network metrics itself.

| Function | Input | Output |
| --- | --- | --- |
| `metrics_fetch` | `{ "names", "period": { "start", "end" } }` | `{ "rows": [...] }` |

## Rollout

1. **This document.**
2. **Names and import, in `orc`:** the naming convention and its checks, the version counter,
   issued names in the state, the name in the publish request and in `core`'s exports,
   `orc metrics import` with CSV, blob storage, and metrics in `orc report`. **Done.**
3. **The protocol:** `metrics_fetch` and `routes.metrics`, the storage metrics capability, and
   both in the Go SDK. **Done.**
4. **Layer:** the storage metrics capability in `orc-plugin-layer`.
5. **AppsFlyer**, then **Singular**.
6. **Acting on metrics**, and feeding them into builds.

## Open questions

1. **Names on networks that rename.** A publisher that renames reports the name it used, which
   `orc` keeps as an alias. A network that changes a name after the fact, or truncates it, is not
   covered: `external_id` covers the networks that report it; whether `orc` needs per-network name
   normalization beyond that is open until AppsFlyer data shows it.
2. **Currency.** `spend` and `revenue` are numbers in the source's currency. A `currency`
   dimension may be enough; conversion stays out of `orc`.
3. **Retention.** How long blobs and storage records are kept, and whether `orc` prunes them.
