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
3. Title the pull request as a [Conventional Commit](https://www.conventionalcommits.org/):
   `feat: ...`, `fix: ...`, `docs: ...`, with `!` after the type for a breaking change
   (`feat!: ...`). A check enforces it.
4. Sign off every commit (see below).

A maintainer reviews every pull request. We squash-merge, so the title becomes the commit
message, and from there the changelog entry: write it for a user, as a short imperative
sentence. Do not edit `CHANGELOG.md` by hand.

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

Releases come from `main`. [release-please](https://github.com/googleapis/release-please) keeps
a release pull request open with the next version and the changelog, built from the commit
titles merged since the last release: `fix:` bumps the patch version, `feat:` the minor version,
and until 1.0 a breaking change also bumps the minor version. Merging that pull request tags the
release, and a workflow attaches binaries for macOS, Linux and Windows with checksums.

## License

By contributing, you agree that your contributions are licensed under the
[Apache License 2.0](LICENSE).
