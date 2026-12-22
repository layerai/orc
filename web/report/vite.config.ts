import { defineConfig } from "vitest/config";

// The build is one script and one stylesheet with fixed names, which orc
// embeds in every HTML report it writes. It goes straight to
// internal/report/app, which is committed so that go install and go build
// need no Node; CI checks that it matches this source.
export default defineConfig({
  oxc: { jsx: { runtime: "automatic", importSource: "preact" } },
  build: {
    outDir: "../../internal/report/app",
    emptyOutDir: true,
    target: "es2022",
    cssCodeSplit: false,
    modulePreload: false,
    reportCompressedSize: true,
    rollupOptions: {
      input: "src/main.tsx",
      output: {
        format: "iife",
        entryFileNames: "app.js",
        assetFileNames: "app.[ext]",
      },
    },
  },
  test: {
    environment: "happy-dom",
  },
});
