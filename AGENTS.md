# Working on orc

- The core engine holds nothing specific to any vendor. Layer, fal, Meta and every other service
  are plugins; never add their names, URLs or API clients here.
- Documents are flat: `version`, `kind`, `name`, `labels`, then the kind's own fields. No
  `metadata`/`spec` nesting, and no text templating inside YAML.
- A node's hash must cover everything that changes its output, and nothing that does not
  (labels, `expires_with` and `publish_with` stay out).
- Plugins reach the outside world only through orc's host functions, which enforce the
  permissions approved in `orc.lock`. Never give a plugin Extism's own HTTP or filesystem access,
  and never pass it a secret.
- `testdata/plugins/testplugin` is a separate Go module, compiled to WebAssembly by the tests
  (`internal/testutil.TestPlugin`). Extend it when a host function changes.
- Every change to the format or the hashing comes with a test in `internal/build` that shows which
  outputs go stale.
- Write American English, and never use an em dash.
- Run `go test ./...` and `golangci-lint run` before committing, sign off every commit
  (`git commit -s`), and title pull requests as Conventional Commits; release-please writes CHANGELOG.md from them.
