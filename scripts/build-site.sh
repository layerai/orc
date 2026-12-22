#!/usr/bin/env bash
# Builds opencreativeruntime.com into the directory given (default: _site):
# site/ as it is, and the orc skill as skill.md. The templates the site links
# to are release assets of layerai/orc-starters, not part of the build.
# Given the release being deployed, it also writes report/latest.json, which
# the report viewer opens reports from development builds with.
set -euo pipefail

out="${1:-_site}"
ref="${2:-}"

rm -rf "$out"
mkdir -p "$out"
cp -R site/. "$out/"
cp skills/orc/SKILL.md "$out/skill.md"
if [[ "$ref" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf '{"version": "%s"}\n' "$ref" > "$out/report/latest.json"
fi

echo "built $out:"
find "$out" -type f | sort
