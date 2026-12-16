# Changelog

All notable changes to `orc` are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/spec/v2.0.0.html). Until 1.0, a minor version may change
the `orc/v1` format.

## [Unreleased]

### Added

- `orc/v1` documents: Project, Entity, Material, Copy, Feed, Asset, Deliverable and Test, read
  from every YAML file in a project directory.
- `orc validate`: typed references, declared axes, build routes and URI schemes, reported with
  file and line.
- Graph expansion of per-axis assets and deliverable matrices, with content hashes that cover
  every input.
- `orc plan`, `orc build` and `orc.lock`: build only what changed, and record what was built from
  what.
- The local backend in `.orc/store`, and the built-in `placeholder` provider.
- `orc init` and `orc graph`.
- Homebrew install: `brew install layerai/tap/orc`, published to `layerai/homebrew-tap` on each
  release.
