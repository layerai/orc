# Changelog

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
