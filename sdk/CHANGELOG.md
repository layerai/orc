# Changelog

The ORC plugin SDK, released as github.com/layerai/orc/sdk with tags sdk/vX.Y.Z.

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
