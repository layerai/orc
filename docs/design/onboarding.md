# Bringing existing work into orc

Status: proposed.

Most teams that try `orc` already ship creatives. They have characters and brand files, copy in a
spreadsheet, finished ads in a folder or a drive, generations on one or more services, and
campaigns running on ad networks with months of metrics behind them. Starting them from a
template throws all of that away. This document says how `orc` and the agent that sets it up take
stock of what a team has, turn it into a project, and adopt what is live, starting with an
existing Meta campaign.

## Goals

- **Start from what the team has.** The setup guide asks before it builds, and turns the answers
  into a project, not a template to fill in.
- **Adopt, never redo.** What exists stays as it is: nothing is generated again, and no live ad is
  replaced or duplicated, until the project changes it.
- **Keep the history.** Metrics already reported for an ad still match it after `orc` adopts it.
- **The engine stays generic.** Reading a campaign is a plugin's work. Core knows publications,
  files and text, not any ad network.
- **Every adoption is reviewed.** An import writes documents, which the user reviews like any other
  change, and `orc plan` shows what each one does.

Non-goals: converting another tool's pipeline definition (a ComfyUI graph, a script) into recipes,
and inferring a matrix from a pile of ads. The agent proposes those with the user; `orc` does not
guess them.

## Taking stock

The setup guide (`site/agents.md`) gains a step before the project starts. The agent asks:

- What the team makes, and where it ships: ad networks, app stores, other channels. Whether
  campaigns are live now, and which ones matter.
- Where creatives come from: an in-house team, an agency, generative services, and where finished
  files live.
- Where copy lives, and in which locales.
- What repeats: events and seasons, and the variants the team tests (hooks, openings, characters).
- How results are measured: the MMP, and the naming convention creatives follow.

With nothing to bring, the user starts from a template, as today. Otherwise the agent maps what
exists to documents:

| What the team has | What it becomes |
| --- | --- |
| Characters, products, the brand, with reference images | `Entity`, its files under `refs` |
| Finished images and videos | `Material`, and a `Deliverable` built `from` it, which only conforms the files to the target |
| Raw footage a recipe consumes, such as gameplay captures | `Material` |
| Copy and its translations | `Copy` |
| An event calendar or a trends list | `Feed` |
| Something made on a generative service that has an ID there | `Asset` with an `Import` |
| A live ad, published by a publisher plugin | `Deliverable` with an `Import` |
| The creative naming convention | `naming` in `project.yaml` |

All of this works today, except that no released generator can import yet (gap 1 below), and a
live ad can be adopted only by the ID its publisher plugin itself gave it. The rest of this
document adds what is missing.

## Gaps

1. **No generator plugin imports.** `generator_import` is in the protocol and the engine, but no
   published plugin implements it, so an asset `Import` fails `orc validate`.
2. **Nothing reads a campaign.** To adopt a campaign the agent needs its ads: their files, text,
   placement and IDs. No plugin function lists what a destination already holds.
3. **An imported deliverable is published again.** Today a deliverable `Import` records the
   publication as out of date, so the first `orc publish` replaces every adopted ad. On an ad
   network that resets each ad's learning and its delivery history. When the deliverable is
   exactly what is live, the publication should be current.
4. **Publishers know only their own IDs.** The Layer publisher's external ID is a Layer channel
   export, so it cannot replace or retire an ad that was not published through Layer.

## Design

### Listing what a publisher holds

A publisher may list what is live at its destination:

| Function | Input | Output |
| --- | --- | --- |
| `publisher_list` | `scope`: a string whose meaning the plugin defines, such as a campaign or an ad set | `{ "items": [...] }`, or `{ "job": "..." }` to poll with `publisher_poll` |

Each item has:

- `external_id`: the ID the publisher replaces and retires it by, as in `publisher_publish`.
- `name`: its name at the destination.
- `target`: the `orc` target it fits, such as `meta.reels`, if the plugin can tell.
- `status`: `live`, `paused` or `in_review`.
- `files`: its media, stored by the plugin through the storage host functions, as store refs with
  `size` and `media_type`.
- `text`: its text by field (`primary_text`, `headline`), and `locale` if the destination records
  one.
- `group`: what it belongs to at the destination (its ad set), for the agent to group by.

A publisher that lists sets `publisher.list: true` in `describe`. The Go SDK sets it for a
publisher that implements `Lister`.

### `orc import`

```sh
orc import layer meta:campaign/120210000000000
orc import layer meta:campaign/120210000000000 --into imported/spring_sale.yaml --files materials/spring_sale
```

`orc import` calls the publisher's `publisher_list` and writes, for each item:

- a `Material` with its files, copied from the store into `--files` (default `materials/<scope>`);
- a `Copy` for each distinct text, shared by the items that use it;
- a `Deliverable` built `from` the material, with its `target` and its `text`;
- an `Import` of the deliverable, with its `external_id`, its `name` and `current: true`.

Names come from the item's name, lowercased, with every run of other characters replaced by `_`;
a name already used gets a suffix. It writes to one file, by default `imported/<scope>.yaml`, and
refuses to write over a file that exists. It changes no state, and an item without a target is
written with `target` empty, which `orc validate` reports, so the user picks one.

The agent then works through the result with the user: it groups ads that differ only by locale or
by a tested variant into one deliverable with a matrix, moves shared files into entities, and
replaces a material with a recipe where the user wants `orc` to make new versions. Each of those
changes the deliverable, so `orc plan` shows what would be published again because of it.

### Adopting a publication as current

An `Import` of a deliverable gains one field:

```yaml
version: orc/v1
kind: Import
name: spring_hero_en
to: deliverable.spring_hero_en
id: 120211234567890
current: true       # what is live is this deliverable as the project describes it now
as: spring_hero_en_0423   # the name it was published under
```

With `current: true`, `orc` builds the deliverable if it is not built, and records the publication
at the deliverable's hash, as if `orc` had published it. It stays current until the deliverable
changes; then the next `orc publish` replaces it through the publisher, with the publication as
`previous`. Without `current`, the publication is recorded out of date, as today.

`as` records the name the item was published under as an alias of the deliverable's first version,
as for a publisher that renames creatives, so metrics already reported under it match. The next
version gets a name from the project's convention.

`current` and `as` are state declarations: no hash covers them, like the rest of `Import`. Lint
and tests still run on an adopted deliverable. One that fails them stays live, since `orc` did not
publish it, and `orc publish` lists it with the reason it would be held back.

### Publishers adopt what they did not publish

`publisher_publish`'s `previous` and `publisher_retire` may name an external ID that the publisher
listed but did not create. A publisher that lists must accept every ID it lists. For the Layer
plugin this needs Layer to adopt an existing ad as a channel export, or to replace and retire an
ad by its Meta ID. Either is Layer's change; the plugin follows.

### Importing generations

The Layer and fal generators implement `Importer`: a Layer model run, or a fal request, by its ID.
The request `orc` sends lets the plugin check that the run fits the asset, such as its recipe and
its media type, and refuse one that does not.

## Rollout

1. `site/agents.md` and `skills/orc/SKILL.md`: the taking-stock step, and the mapping above for what
   works today. Live ads from elsewhere are not adopted yet; the guide says so.
2. `current` and `as` on `Import`, with tests in `internal/build` and `internal/statedecl`.
3. `publisher_list`, `Lister` in the SDK, `orc import`, and testplugin support for listing.
4. The Layer plugin: `Lister` for Meta campaigns and ad sets, and replacing and retiring adopted
   ads, once Layer can.
5. `Importer` in the Layer and fal plugins.
6. The setup guide and the skill describe `orc import` once a released plugin supports it.

## Open questions

- Should `orc import` read a destination's metrics history along with the ads, or leave that to
  `orc metrics import` with the aliases `as` records? The second keeps import fast, but the user
  must know to run it.
- Some ads carry several files (a carousel, a video with its thumbnail). Is one material per ad,
  holding every file in order, enough, or does an item need roles for its files?
- An ad set's targeting, budget and schedule are not part of a deliverable. Should a publisher's
  config keep pointing at existing ad sets, or should `orc import` propose that config too?
