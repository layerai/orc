# The report's app

`orc report` writes an HTML page that holds the report as JSON and this app, which shows it. The
app is TypeScript and Preact, built with Vite into one script and one stylesheet in
`internal/report/app`, which orc embeds with `go:embed`.

The build is committed, so `go install` and `go build` need no Node. Whoever changes this
directory builds it and commits both:

```sh
mise run report:build   # npm ci && npm run build
mise run report:test    # npm ci && npm test
```

CI fails if `internal/report/app` differs from what this source builds.

## Working on it

```sh
go run ./cmd/orc report <project> --format json > web/report/report.dev.json
cd web/report && npm run dev
```

`npm run dev` serves the app with `report.dev.json` in place of the JSON orc embeds. That file has
no previews of the outputs; for those, write a real page with `orc report -o report.html` after
`mise run report:build` and `go build`.

`test/frostfall.json` is the model the tests render. Write it again when the model changes; see
`test/README.md`.

## Rules

- The page makes no network requests and works offline: no CDN, no web fonts, no fetches. Its
  Content-Security-Policy blocks them anyway.
- `src/model.ts` mirrors the Go types in `internal/report`; change both together.
- Every color is a CSS variable with a light and a dark value in `src/app.css`.
- Links to services are only `https:` URLs, and open in a new tab (`src/external.tsx`).
