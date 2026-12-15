# Contributing to ORC

Thanks for helping build ORC. This guide covers the engine (`orc`); the other ORC repositories
follow the same rules and add their own notes.

## Before you start

- **Bugs:** open an issue with the smallest project that shows the problem.
- **Changes to the format** (a new kind, a new field, a change in what a hash covers): open an
  issue first. The format is a contract with every project and plugin, so it is agreed before it
  is coded.
- **Small fixes** (docs, error messages, tests): a pull request is enough.
- **Security issues:** never in public. See [SECURITY.md](SECURITY.md).

Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## Development setup

Tool versions are pinned in [`mise.toml`](mise.toml).

```sh
mise install
go build ./...
go test ./...
golangci-lint run
```

Try a change against the example project:

```sh
go run ./cmd/orc plan testdata/frostfall
```

## Rules the code follows

- **The core stays vendor-neutral.** No service names, URLs or API clients in the engine; those
  belong in plugins.
- **Documents stay flat.** `version`, `kind`, `name`, `labels`, then the kind's own fields. No
  `metadata`/`spec` nesting, no templating inside YAML.
- **A hash covers everything that changes an output, and nothing else.** Any change to what a
  node's hash includes comes with a test in `internal/build` that shows which outputs go stale.
- **Errors point at a file and line** and say how to fix the problem.
- **Write American English** in code, comments and docs, and avoid em dashes.

## Pull requests

1. Fork, branch from `main`, and keep each pull request to one change.
2. Add or update tests. `go test ./...` and `golangci-lint run` must pass.
3. Add a line under **Unreleased** in [CHANGELOG.md](CHANGELOG.md) when users will notice the
   change.
4. Sign off every commit (see below).

A maintainer reviews every pull request. We squash-merge, so the pull request title becomes the
commit message: write it as a short imperative sentence, with a [Conventional
Commits](https://www.conventionalcommits.org/) prefix (`feat:`, `fix:`, `docs:`).

## Developer Certificate of Origin

ORC uses the [Developer Certificate of Origin](https://developercertificate.org/) (DCO) instead
of a contributor license agreement. By signing off a commit you certify that you wrote it, or
otherwise have the right to submit it under the project's license (Apache-2.0).

Sign off by adding `-s` to every commit:

```sh
git commit -s -m "fix: report the file of a duplicate name"
```

This adds a `Signed-off-by: Your Name <you@example.com>` line matching your commit author. A
check on every pull request verifies it. To sign off commits you already made:

```sh
git rebase --signoff main
```

## Releases

Maintainers tag `vX.Y.Z` on `main`; a workflow builds binaries for macOS, Linux and Windows and
publishes them with checksums. Until 1.0, minor versions may change the format.

## License

By contributing, you agree that your contributions are licensed under the
[Apache License 2.0](LICENSE).
