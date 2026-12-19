#!/usr/bin/env bash
# Builds opencreativeruntime.com into the directory given (default: _site):
# site/ as it is, and the orc skill as skill.md. The templates the site links
# to are release assets of layerai/orc-starters, not part of the build.
set -euo pipefail

out="${1:-_site}"

rm -rf "$out"
mkdir -p "$out"
cp -R site/. "$out/"
cp skills/orc/SKILL.md "$out/skill.md"

echo "built $out:"
find "$out" -type f | sort
