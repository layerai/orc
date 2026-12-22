# Reviews

Status: proposed.

A review is a person looking at an asset before anything is built from it: approving it as it is,
or replacing it with one they approve instead. Some assets need one, such as a hero video or a
playable that a creative must sign off on before it goes into every deliverable.

This document defines how a project asks for a review, how a plugin runs one on its own service,
how a build waits for it without anyone at a terminal, and what the state records.

## Goals

- **The plugin's service runs the review.** A person reviews where the asset lives, with that
  service's own tools for looking at it and making a new one. `orc` never shows a picker; it shows
  a link and waits.
- **No one has to be at a terminal.** A build that reaches a review builds everything else it can,
  then stops and says what it waits for. The next build picks the review up where it was, the way
  it picks up any job still in flight. Waiting at a terminal is a convenience on top of that.
- **A review never pays for a generation twice.** Adding a review to an asset that is already built
  asks for a review of the files it has, and does not make it again.
- **The engine stays generic.** A review is a job state and a link. `orc` never reads the link.

Non-goals for the first version: reviews `orc` runs itself (`orc pending`, `orc answer`) for
plugins whose service has no review of its own, more than one reviewer, and human judges for
tests. Each builds on this and comes later.

## The project

An asset asks for a review with two fields:

```yaml
version: 1
kind: asset
name: hero
recipe: video.generate
prompt: A sled crests the hill at dawn
review: approve
review_timeout: 72h
```

- `review` takes one value, `approve`: a person approves the asset, either the files the generator
  made or files they made instead.
- `review_timeout` is optional. A review not finished this long after it began is canceled, and
  the asset fails with `review timed out after 72h`. Without it a review waits until it is
  finished or canceled.

Neither field is in the node's hash. They decide who signs off on an output, not what the output
is, the same as `labels`. What a person approves changes the asset's outputs, and everything built
from it goes stale through those outputs: each state entry records the outputs it was built from
(`built_from`), so this holds in the build after the review, not only in the one that ran it.

Only assets take a review. A deliverable is assembled from assets and ships as built; a check that
a deliverable is right is a test.

## The plugin protocol

### Describe

A generator that runs reviews sets `generator.review: true` in `describe`. `orc validate` refuses a
review of an asset whose recipe is routed to a generator without it, or to the placeholder.

### Generate

The request gains a `review` field when the asset asks for one:

```json
{"node": "asset.hero", "recipe": "video.generate", "prompt": "...",
 "review": {"mode": "approve"}}
```

The plugin generates as usual. When the files are ready, instead of reporting the job done, it
reports it waiting:

```json
{"state": "waiting",
 "input": {"url": "https://example.com/review/abc", "message": "Approve the hero video, or make a new one"},
 "poll_after_ms": 60000}
```

`orc` keeps polling, at the interval the plugin asks for. When the person approves, the plugin
reports the job done with the approved files, whether those are the files it generated or new
ones, and the resources for them, as for any job:

```json
{"state": "done", "outputs": [...], "resources": [...], "reviewed_by": "opaque-id"}
```

`reviewed_by` is optional and opaque: whatever the service calls the person. `orc` records it.

A plugin that returns outputs at once, with no job, has made files a person has not seen: `orc`
records them and sends a second request, to review those files (below).

Rejecting without a replacement is not an answer: the person makes a new one, or the review waits.
To give up on an asset, cancel the review.

### Review of files already built

When an asset that is already built gains a review, `orc` asks for a review of its files instead
of generating again:

```json
{"node": "asset.hero", "recipe": "video.generate", "prompt": "...",
 "review": {"mode": "approve", "outputs": [{"ref": "sha256:...", "size": 123, "media_type": "video/mp4", "id": "..."}]}}
```

With `review.outputs` set the plugin must not generate. It starts a review of those files and
reports it waiting, as above. The files stay the asset's while they are reviewed. Outputs returned
at once for such a request are what the person approved.

### One link for several reviews

A plugin may send the same link for several jobs, such as one session in which a person reviews
a video and a playable together. `orc` shows each link once, with the nodes waiting on it.

## The engine

### State

A job in flight records when it began waiting and the link it waits on:

```json
"asset.hero": {
  "hash": "...",
  "job": {"id": "...", "submitted_at": "...", "waiting_since": "...", "url": "...", "message": "..."}
}
```

A finished review records who approved what and when:

```json
"asset.hero": {
  "hash": "...", "outputs": ["sha256:..."],
  "review": {"approved_at": "...", "by": "opaque-id"}
}
```

An asset whose node asks for a review and whose entry has no `review` is not done, even when its
hash matches.

### Plan

| Situation                                        | Action   |
| ------------------------------------------------ | -------- |
| Not built, asks for a review                     | `create`, marked `review` |
| Built and reviewed, unchanged                    | none     |
| Built, gains a review                            | `review` (new action: no generation) |
| Built, its hash changes                          | `rebuild`, marked `review`: the new files are reviewed again |
| Job waiting on a review                          | `resume` |
| Drops its review                                 | none: the outputs stay, the record is cleared, and a review of them still waiting is canceled (the plan shows it as `x`, a review to cancel) |

A saved plan records these like any other change.

### Build

A build continues past a waiting review. It builds every node that does not depend on the asset,
holds every node that does, and at the end reports what waits:

```
Waiting for review:
  https://example.com/review/abc
    Approve the hero video, or make a new one
    asset.hero, asset.playable

Built 14, waiting on 2, 6 held for them. Run orc build again once the review is done.
```

- **At a terminal** (`--input=wait`, the default when stdin is a terminal and `--json` is not set),
  `orc build` prints the link and keeps polling until every review is done. Ctrl-C leaves them
  waiting; the next build resumes them.
- **Otherwise** (`--input=never`, implied by `--json`), it exits once nothing else can be built,
  with exit code 3: waiting, not failed.

A waiting review is not a failure: the build record lists the waiting nodes, not a failed one,
and the reviewed ones.

With `--json`, a review adds two events:

```json
{"event":"waiting","node":"asset.hero","job":"...","url":"https://example.com/review/abc","message":"asset.hero waits for a review at https://example.com/review/abc: Approve the hero video, or make a new one"}
{"event":"reviewed","node":"asset.hero","outputs":["sha256:..."],"by":"opaque-id","message":"approved asset.hero (by opaque-id)"}
```

and `done` lists `reviewed`, `waiting` and `held` nodes next to `built` and `retired`. A link is
announced once per build, however often the build polls it.

### Timeout

When a review has waited longer than `review_timeout` (a duration like `72h`, or days like `3d`)
since `waiting_since`, the next poll cancels the job through the plugin's `cancel` and fails the
asset. The next build plans it as `create` again, or, for a review of files already built, keeps
them and plans `review` again. The timeout is checked when `orc` polls, so a build that is not running ends nothing; a
runner that wants a review to end on time runs a build when it is due.

### Saved plans

A saved plan survives a build that stops to wait: checking it against the current plan accepts
what the state has since reached (see `plan.Saved.Match`).

## Publishing

`orc publish` holds a deliverable until every asset it is made from, directly or not, is approved,
even one built before the asset asked for a review.

## Report and snapshot

An output waiting for a review, or for one to be asked, has the status `in-review`. The snapshot
adds the asset's `review` and, in `built`, the job's `waiting` (`since`, `url`, `message`) and the
`review` record.

## Rollout

1. Done: saved plans accept changes the state has since reached, and state entries record what they
   were built from.
2. In progress, with step 3: the protocol: `waiting`, `input`, `review` in the request, `reviewed_by`, the `review`
   capability, in `internal/generator` and the SDK, with testgenerator support.
3. The engine: the `review` and `review_timeout` fields, state, plan actions, the build continuing
   past a waiting node, exit code 3, the JSON events. Tests in `internal/build` show that neither
   field changes a hash, and which outputs go stale when a review replaces an asset.
4. Docs: README, `skills/orc/SKILL.md`, `site/agents.md`.

## Later

- `orc pending` and `orc answer`, for reviews `orc` runs itself when a plugin cannot.
- Human judges: a test with `judge: human`, or a model judge that asks a person when unsure.
- More review modes, such as picking one of several candidates.
