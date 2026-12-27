# Changelog

The ORC plugin SDK, released as github.com/layerai/orc/sdk with tags sdk/vX.Y.Z.

## [0.11.0](https://github.com/layerai/orc/compare/sdk/v0.10.0...sdk/v0.11.0) (2026-12-27)


### Features

* keep what a plugin made when its call fails ([#104](https://github.com/layerai/orc/issues/104)) ([b757023](https://github.com/layerai/orc/commit/b75702320ac424ba6b5e4771f802c4280558ff99))

## [0.10.0](https://github.com/layerai/orc/compare/sdk/v0.9.0...sdk/v0.10.0) (2026-12-22)


### Features

* plugins can report a URL with each resource ([#94](https://github.com/layerai/orc/issues/94)) ([a1488e5](https://github.com/layerai/orc/commit/a1488e5373c9e97cadb60992fbaaa95f50f72e40))
* **report:** links to what plugins made on their services ([#95](https://github.com/layerai/orc/issues/95)) ([b557537](https://github.com/layerai/orc/commit/b55753770a61f5eea78e26326b8077e8e3be320e))
* reviews, a person approving an asset before anything is built from it ([#88](https://github.com/layerai/orc/issues/88)) ([25ae906](https://github.com/layerai/orc/commit/25ae906ce2a341722c732bcb3ee9cd6b5ef1fce6))

## [0.9.0](https://github.com/layerai/orc/compare/sdk/v0.8.0...sdk/v0.9.0) (2026-12-20)


### Features

* let plugins read and store files with orc_store_read and orc_store_put ([#74](https://github.com/layerai/orc/issues/74)) ([7e4d912](https://github.com/layerai/orc/commit/7e4d9121a7beef8f7a98c7d0a40a6a01a963b006))

## [0.8.0](https://github.com/layerai/orc/compare/sdk/v0.7.0...sdk/v0.8.0) (2026-12-18)


### Features

* import metrics from plugins, and keep them in storage plugins ([#57](https://github.com/layerai/orc/issues/57)) ([247d494](https://github.com/layerai/orc/commit/247d4947df1993c052ea2e50eaf393cbc8a53735))

## [0.7.0](https://github.com/layerai/orc/compare/sdk/v0.6.0...sdk/v0.7.0) (2026-12-17)


### ⚠ BREAKING CHANGES

* the plugin types provider, backend and results are now generator, storage and metrics, with their functions renamed to match (generator_submit, storage_put_url, metrics_fetch). The project keys backend and routes.build are now storage and routes.generate, and orc results import is orc metrics import. Plugins must be rebuilt with the new SDK.
* a project with a feed needs its source readable once, to pin the first snapshot, and orc releases before this one cannot read a lock that pins feeds. Assets that read a whole feed rebuild once, as its hash now covers the snapshot instead of the declaration.

### Features

* generator annotations, multipart uploads and config-derived hosts ([#56](https://github.com/layerai/orc/issues/56)) ([3b54e0d](https://github.com/layerai/orc/commit/3b54e0d390974dde2c2eb5f0aec69da14659d6f9))
* import existing work and carry state over renames ([#53](https://github.com/layerai/orc/issues/53)) ([74f0529](https://github.com/layerai/orc/commit/74f05295b0d45d6dac6dc93617696d696fed9304))
* name published creatives and import results from CSV ([#52](https://github.com/layerai/orc/issues/52)) ([3e413a5](https://github.com/layerai/orc/commit/3e413a53daf31ff8cddc427f54800dd4c8feebd8))
* pin feed snapshots in orc.lock and act on their change policies ([#47](https://github.com/layerai/orc/issues/47)) ([8022ae8](https://github.com/layerai/orc/commit/8022ae8527154b2bc8cb891cd70ccd719d7258e6))
* rename plugin types to generator, storage and metrics ([#54](https://github.com/layerai/orc/issues/54)) ([f764ecb](https://github.com/layerai/orc/commit/f764ecb4de9a48a584390fc6e2c3febb35261059))
* resolve feed sources with feed plugins ([#49](https://github.com/layerai/orc/issues/49)) ([d34dbac](https://github.com/layerai/orc/commit/d34dbac19e3e2021e5a2e7229d84004f6cfbb46d))
* send a credential as a query parameter ([#55](https://github.com/layerai/orc/issues/55)) ([41fae8e](https://github.com/layerai/orc/commit/41fae8e2716b53ca16091c9394836b1d0cbbed1a))

## [0.6.0](https://github.com/layerai/orc/compare/sdk/v0.5.0...sdk/v0.6.0) (2026-12-16)


### Features

* backend plugins, with the local store as their cache ([#39](https://github.com/layerai/orc/issues/39)) ([d9b4512](https://github.com/layerai/orc/commit/d9b4512f0d2b1c99a6a78eabd49281021b2ccfed))
* keep the IDs plugins make in the state, and pass them back ([#40](https://github.com/layerai/orc/issues/40)) ([a72eedc](https://github.com/layerai/orc/commit/a72eedc248afc73cb530b8ac2f3529ff17b32837))
* let providers list their models ([#37](https://github.com/layerai/orc/issues/37)) ([e08a8db](https://github.com/layerai/orc/commit/e08a8db1ae01e773ce65a7e819250a22c180ef17))
* pin the judge's model in routes.judge ([#41](https://github.com/layerai/orc/issues/41)) ([3b2f11f](https://github.com/layerai/orc/commit/3b2f11f512c12732e523154420d212674e69ba39))

## [0.5.0](https://github.com/layerai/orc/compare/sdk/v0.4.0...sdk/v0.5.0) (2026-12-16)


### Features

* pin models in build routes ([#33](https://github.com/layerai/orc/issues/33)) ([8c34377](https://github.com/layerai/orc/commit/8c34377eca3e8e160477291a5965cc63bc6b6767))
* publish deliverables ([#35](https://github.com/layerai/orc/issues/35)) ([2e1b9d4](https://github.com/layerai/orc/commit/2e1b9d419b04957da37f4338ebcf4efd81cea426))

## [0.4.0](https://github.com/layerai/orc/compare/sdk/v0.3.0...sdk/v0.4.0) (2026-12-16)


### Features

* judge tests with plugins ([#28](https://github.com/layerai/orc/issues/28)) ([60cce5a](https://github.com/layerai/orc/commit/60cce5a7bd84c5b5beef7b90f7c347798f8a9c13))

## 0.3.0 (2026-12-16)

The first tagged release: register a plugin description and a Provider; host functions for HTTP, the store, logging and config; input files described with their size and media type.
