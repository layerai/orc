# Changelog

## [0.15.0](https://github.com/layerai/orc/compare/v0.14.0...v0.15.0) (2026-12-27)


### Features

* keep what a plugin made when its call fails ([#104](https://github.com/layerai/orc/issues/104)) ([b757023](https://github.com/layerai/orc/commit/b75702320ac424ba6b5e4771f802c4280558ff99))

## [0.14.0](https://github.com/layerai/orc/compare/v0.13.0...v0.14.0) (2026-12-22)


### Features

* plugins can report a URL with each resource ([#94](https://github.com/layerai/orc/issues/94)) ([a1488e5](https://github.com/layerai/orc/commit/a1488e5373c9e97cadb60992fbaaa95f50f72e40))
* **report:** a library with fuzzy search, facets, a matrix and a lightbox ([#91](https://github.com/layerai/orc/issues/91)) ([b94a41f](https://github.com/layerai/orc/commit/b94a41f4ba185da8c936aebf4cbea2ea46d53d2a))
* **report:** a report as a directory, or served live on this machine ([#96](https://github.com/layerai/orc/issues/96)) ([896a1fc](https://github.com/layerai/orc/commit/896a1fc4f786d95ad73fad90392c9fb5d89f35eb))
* **report:** links to what plugins made on their services ([#95](https://github.com/layerai/orc/issues/95)) ([b557537](https://github.com/layerai/orc/commit/b55753770a61f5eea78e26326b8077e8e3be320e))
* **report:** the graph by declaration, with the plan, an axis slice, pan and zoom ([#93](https://github.com/layerai/orc/issues/93)) ([aa51d77](https://github.com/layerai/orc/commit/aa51d77521cf7339c055dfd286b3bb7adaa55aa2))
* **report:** the plan, with every rebuild under the change it comes from ([#92](https://github.com/layerai/orc/issues/92)) ([26d064a](https://github.com/layerai/orc/commit/26d064a01181cc2ae63ff19cc40d84478665b06f))
* reviews, a person approving an asset before anything is built from it ([#88](https://github.com/layerai/orc/issues/88)) ([25ae906](https://github.com/layerai/orc/commit/25ae906ce2a341722c732bcb3ee9cd6b5ef1fce6))
* save a plan to build later, and report build progress as JSON lines ([#82](https://github.com/layerai/orc/issues/82)) ([aee9a3d](https://github.com/layerai/orc/commit/aee9a3d83b7dfc78b4f88b5b211550be6c4d3da6))
* **site:** a report viewer that opens report.json in the browser ([#97](https://github.com/layerai/orc/issues/97)) ([31a8f21](https://github.com/layerai/orc/commit/31a8f210a5acae1dfaab00d65c2352fb7c6abff7))
* the HTML report is an app, with views and light and dark modes ([#90](https://github.com/layerai/orc/issues/90)) ([507b7af](https://github.com/layerai/orc/commit/507b7af8baac471398dbed9e36935de07510f568))


### Bug Fixes

* cancel a review the asset dropped, even when nothing else changes ([#103](https://github.com/layerai/orc/issues/103)) ([a5f0323](https://github.com/layerai/orc/commit/a5f0323e0b0380171f4884578bd5046b8f1d42f8))
* finish a saved plan after a partial build, and rebuild what used an input made again ([#85](https://github.com/layerai/orc/issues/85)) ([29307eb](https://github.com/layerai/orc/commit/29307ebe988297575b5a20c7abf41e981c7e1c5a))
* **install:** find the latest orc release without GitHub's API ([#100](https://github.com/layerai/orc/issues/100)) ([2a71490](https://github.com/layerai/orc/commit/2a7149066fcff47facad1f847a01a22efac455b5))

## [0.13.0](https://github.com/layerai/orc/compare/v0.12.0...v0.13.0) (2026-12-20)


### Features

* let the http state store keep its snapshot at snapshot_address ([#81](https://github.com/layerai/orc/issues/81)) ([755c85c](https://github.com/layerai/orc/commit/755c85cff8bc8999b85815176b8da28a4beaba2a))
* move a project to and from a JSON bundle with orc pack and orc unpack ([#79](https://github.com/layerai/orc/issues/79)) ([235836f](https://github.com/layerai/orc/commit/235836fb78cf8f8c238f5ea7b8119707e2d26bd7))
* write a versioned snapshot of the graph beside the state ([#78](https://github.com/layerai/orc/issues/78)) ([4db3223](https://github.com/layerai/orc/commit/4db32231378a624d3c04c3f1b39c696b085f4433))

## [0.12.0](https://github.com/layerai/orc/compare/v0.11.0...v0.12.0) (2026-12-20)


### Features

* let plugins read and store files with orc_store_read and orc_store_put ([#74](https://github.com/layerai/orc/issues/74)) ([7e4d912](https://github.com/layerai/orc/commit/7e4d9121a7beef8f7a98c7d0a40a6a01a963b006))

## [0.11.0](https://github.com/layerai/orc/compare/v0.10.0...v0.11.0) (2026-12-20)


### Features

* wait longer for slow jobs with --job-timeout ([#71](https://github.com/layerai/orc/issues/71)) ([fd3f05b](https://github.com/layerai/orc/commit/fd3f05bb37cf0a42f137e6847516b8072cb01bdf))

## [0.10.0](https://github.com/layerai/orc/compare/v0.9.0...v0.10.0) (2026-12-19)


### Features

* add a social preview image, an icon and SEO metadata to the site ([#68](https://github.com/layerai/orc/issues/68)) ([680be60](https://github.com/layerai/orc/commit/680be608626ed2cb96a2a8cd7932a8f6d7197cdc))

## [0.9.0](https://github.com/layerai/orc/compare/v0.8.0...v0.9.0) (2026-12-19)


### Features

* hold deliverables back until their publish_from date ([#63](https://github.com/layerai/orc/issues/63)) ([139fe0d](https://github.com/layerai/orc/commit/139fe0dfab59cb0c094a3c784be3e95eab06b264))
* set up orc with one prompt, from opencreativeruntime.com ([#66](https://github.com/layerai/orc/issues/66)) ([bbaa2b5](https://github.com/layerai/orc/commit/bbaa2b59705d5b5e826ddadb119777371c98bae7))


### Bug Fixes

* install plugins from private repositories with GITHUB_TOKEN ([#65](https://github.com/layerai/orc/issues/65)) ([2b52e02](https://github.com/layerai/orc/commit/2b52e0225757246ed4b23a0dd8f1cdc75dc3ff4c))
* say to pass -y when a prompt gets no answer ([#67](https://github.com/layerai/orc/issues/67)) ([04c3a12](https://github.com/layerai/orc/commit/04c3a126dba23b39731e623ce15925eaea60a39e))

## [0.8.0](https://github.com/layerai/orc/compare/v0.7.0...v0.8.0) (2026-12-18)


### Features

* import metrics from plugins, and keep them in storage plugins ([#57](https://github.com/layerai/orc/issues/57)) ([247d494](https://github.com/layerai/orc/commit/247d4947df1993c052ea2e50eaf393cbc8a53735))

## [0.7.0](https://github.com/layerai/orc/compare/v0.6.0...v0.7.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* the plugin types provider, backend and results are now generator, storage and metrics, with their functions renamed to match (generator_submit, storage_put_url, metrics_fetch). The project keys backend and routes.build are now storage and routes.generate, and orc results import is orc metrics import. Plugins must be rebuilt with the new SDK.
* a project with a feed needs its source readable once, to pin the first snapshot, and orc releases before this one cannot read a lock that pins feeds. Assets that read a whole feed rebuild once, as its hash now covers the snapshot instead of the declaration.
* an Entity with trained: is now an unknown field error; delete the line.

### Features

* add orc report, with html, csv and json reporters ([#50](https://github.com/layerai/orc/issues/50)) ([5a83dc9](https://github.com/layerai/orc/commit/5a83dc94b32c62461a2d71f517fa857ea8a0b4bb))
* generator annotations, multipart uploads and config-derived hosts ([#56](https://github.com/layerai/orc/issues/56)) ([3b54e0d](https://github.com/layerai/orc/commit/3b54e0d390974dde2c2eb5f0aec69da14659d6f9))
* import existing work and carry state over renames ([#53](https://github.com/layerai/orc/issues/53)) ([74f0529](https://github.com/layerai/orc/commit/74f05295b0d45d6dac6dc93617696d696fed9304))
* name published creatives and import results from CSV ([#52](https://github.com/layerai/orc/issues/52)) ([3e413a5](https://github.com/layerai/orc/commit/3e413a53daf31ff8cddc427f54800dd4c8feebd8))
* pin feed snapshots in orc.lock and act on their change policies ([#47](https://github.com/layerai/orc/issues/47)) ([8022ae8](https://github.com/layerai/orc/commit/8022ae8527154b2bc8cb891cd70ccd719d7258e6))
* remove the entity's unused trained field ([#44](https://github.com/layerai/orc/issues/44)) ([b916e11](https://github.com/layerai/orc/commit/b916e11d687c8f392c935076b8dc3518921c23a3))
* rename plugin types to generator, storage and metrics ([#54](https://github.com/layerai/orc/issues/54)) ([f764ecb](https://github.com/layerai/orc/commit/f764ecb4de9a48a584390fc6e2c3febb35261059))
* resolve feed sources with feed plugins ([#49](https://github.com/layerai/orc/issues/49)) ([d34dbac](https://github.com/layerai/orc/commit/d34dbac19e3e2021e5a2e7229d84004f6cfbb46d))
* send a credential as a query parameter ([#55](https://github.com/layerai/orc/issues/55)) ([41fae8e](https://github.com/layerai/orc/commit/41fae8e2716b53ca16091c9394836b1d0cbbed1a))

## [0.6.0](https://github.com/layerai/orc/compare/v0.5.0...v0.6.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* every asset a plugin built goes stale once, and every case a plugin judge judged is due again. Projects with path plugins must run orc init once.
* orc.lock moves to format 2, which older orc refuses. Build records no longer travel with the repo.

### Features

* backend plugins, with the local store as their cache ([#39](https://github.com/layerai/orc/issues/39)) ([d9b4512](https://github.com/layerai/orc/commit/d9b4512f0d2b1c99a6a78eabd49281021b2ccfed))
* hash plugin releases and config into what they build ([#36](https://github.com/layerai/orc/issues/36)) ([7d3feb8](https://github.com/layerai/orc/commit/7d3feb8395e2be7088753796d2ab0775aa18b642))
* keep the IDs plugins make in the state, and pass them back ([#40](https://github.com/layerai/orc/issues/40)) ([a72eedc](https://github.com/layerai/orc/commit/a72eedc248afc73cb530b8ac2f3529ff17b32837))
* let providers list their models ([#37](https://github.com/layerai/orc/issues/37)) ([e08a8db](https://github.com/layerai/orc/commit/e08a8db1ae01e773ce65a7e819250a22c180ef17))
* move build state from orc.lock to first-party state stores ([#26](https://github.com/layerai/orc/issues/26)) ([057e650](https://github.com/layerai/orc/commit/057e650a4e6e44da6bc604f3a3764861c4645027))
* pin models in build routes ([#33](https://github.com/layerai/orc/issues/33)) ([8c34377](https://github.com/layerai/orc/commit/8c34377eca3e8e160477291a5965cc63bc6b6767))
* pin the judge's model in routes.judge ([#41](https://github.com/layerai/orc/issues/41)) ([3b2f11f](https://github.com/layerai/orc/commit/3b2f11f512c12732e523154420d212674e69ba39))
* publish deliverables ([#35](https://github.com/layerai/orc/issues/35)) ([2e1b9d4](https://github.com/layerai/orc/commit/2e1b9d419b04957da37f4338ebcf4efd81cea426))


### Bug Fixes

* pass images that do not decode through conforming ([#31](https://github.com/layerai/orc/issues/31)) ([ed1bbc1](https://github.com/layerai/orc/commit/ed1bbc194dc8b35008c31638b2d6ed467d43de05))

## [0.5.0](https://github.com/layerai/orc/compare/v0.4.0...v0.5.0) (2026-12-16)


### Features

* judge tests with plugins ([#28](https://github.com/layerai/orc/issues/28)) ([60cce5a](https://github.com/layerai/orc/commit/60cce5a7bd84c5b5beef7b90f7c347798f8a9c13))

## [0.4.0](https://github.com/layerai/orc/compare/v0.3.1...v0.4.0) (2026-12-16)


### Features

* pin the example to orc-targets 0.4.0, and conform each file once per build ([#27](https://github.com/layerai/orc/issues/27)) ([9c0e91b](https://github.com/layerai/orc/commit/9c0e91b991dea3c77b1e7bac5c7c9e7dfee1f927))


### Bug Fixes

* report build errors, and resubmit jobs a provider ended ([#24](https://github.com/layerai/orc/issues/24)) ([99bb769](https://github.com/layerai/orc/commit/99bb76929e20899f6878ae0f3a8ee01734dfd7bd))

## [0.3.1](https://github.com/layerai/orc/compare/v0.3.0...v0.3.1) (2026-12-16)


### Bug Fixes

* lint QuickTime files, and pin the example to orc-targets 0.3.0 ([#21](https://github.com/layerai/orc/issues/21)) ([10c4833](https://github.com/layerai/orc/commit/10c48332ae147fc7a3cda0d259b3efbc147b73a9))

## [0.3.0](https://github.com/layerai/orc/compare/v0.2.0...v0.3.0) (2026-12-16)


### Features

* describe input files with their size and media type ([#14](https://github.com/layerai/orc/issues/14)) ([84c5432](https://github.com/layerai/orc/commit/84c543212bfb6f89bc93631322ba7b25c5e178f4))
* **lint:** check video and audio durations against the target ([#18](https://github.com/layerai/orc/issues/18)) ([aee2e9e](https://github.com/layerai/orc/commit/aee2e9eb6b6e3d6489ad99aa2e60c6b96ace036a))
* target specs, conforming, lint and test ([#13](https://github.com/layerai/orc/issues/13)) ([14035ca](https://github.com/layerai/orc/commit/14035caf708a4f7bd9e71654202755a49575c820))


### Bug Fixes

* pin the example to orc-targets 0.2.0 ([#17](https://github.com/layerai/orc/issues/17)) ([e877ba8](https://github.com/layerai/orc/commit/e877ba8543ba23ef9bd39d7f066853ba5a2120f7))

## [0.2.0](https://github.com/layerai/orc/compare/v0.1.0...v0.2.0) (2026-12-16)


### Features

* add fmt, split and merge commands ([#8](https://github.com/layerai/orc/issues/8)) ([f815074](https://github.com/layerai/orc/commit/f815074f57b39f0aaccf17acf9384fa0592f1f85))
* build with plugin providers, and the Go SDK ([#11](https://github.com/layerai/orc/issues/11)) ([54857cb](https://github.com/layerai/orc/commit/54857cb96ae39709ce6f7180cea5559b12db1556))
* plugin runtime ([#7](https://github.com/layerai/orc/issues/7)) ([adfabad](https://github.com/layerai/orc/commit/adfabadda93f62a72dc4e42979e56f150bdd7f22))
* publish a Homebrew cask on each release ([#9](https://github.com/layerai/orc/issues/9)) ([b409e5c](https://github.com/layerai/orc/commit/b409e5c695345ee364ed19d96d3b0a43485bb1cb))

## 0.1.0 (2026-12-15)


### Features

* orc engine, first milestone ([8949ddb](https://github.com/layerai/orc/commit/8949ddbb16bf36aebb057cbc494e6f4baf72fbc9))
