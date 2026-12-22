# Working on orc

- The core engine holds nothing specific to any vendor. Layer, fal, Meta and every other service
  are plugins; never add their names, URLs or API clients here. State stores are the one
  exception: each lives in its own package under `internal/statestore`, built in, never a plugin,
  and must pass `statestore/storetest`.
- Documents are flat: `version`, `kind`, `name`, `labels`, then the kind's own fields. No
  `metadata`/`spec` nesting, and no text templating inside YAML.
- A node's hash must cover everything that changes its output, and nothing that does not
  (labels, `expires_with` and `publish_with` stay out).
- Plugins never rely on their service storing ORC's names or keys. A plugin reports the IDs of
  what it makes as resources; orc keeps them in the state and passes them back in requests.
- Plugins reach the outside world only through orc's host functions, which enforce the
  permissions approved in `orc.lock`. Never give a plugin Extism's own HTTP or filesystem access,
  and never pass it a secret.
- `testdata/plugins/testplugin` and `testdata/plugins/testgenerator` are separate Go modules,
  compiled to WebAssembly by the tests (`internal/testutil`). Extend testplugin when a host
  function changes, and testgenerator when the generator protocol changes.
- `sdk/` is its own module and compiles only for `GOOS=wasip1 GOARCH=wasm`. Its JSON types mirror
  `internal/generator` and `internal/plugin`; change both sides together.
- The HTML report's app lives in `web/report`, and its build in `internal/report/app` is committed
  so that `go install` needs no Node. After changing `web/report`, run `mise run report:build` and
  commit the build too; CI fails when they differ. Reports work offline: the app never loads
  anything from the network.
- Every change to the format or the hashing comes with a test in `internal/build` that shows which
  outputs go stale.
- `skills/orc/SKILL.md` and `site/agents.md` tell coding agents how to use the CLI, and the site
  deploys them with each release. When a change adds, renames or changes a command, a flag or a
  document field they mention, update them in the same pull request.
- Write American English, and never use an em dash.
- Run `go test ./...` and `golangci-lint run` before committing, sign off every commit
  (`git commit -s`), and title pull requests as Conventional Commits; release-please writes CHANGELOG.md from them.
