#!/usr/bin/env bash
# Checks that every skill's SKILL.md opens with front matter naming the skill
# after its directory and describing when to use it.
set -euo pipefail

status=0

for skill in skills/*/; do
  name=$(basename "$skill")
  file="${skill}SKILL.md"

  if [ ! -f "$file" ]; then
    echo "::error file=$file::skill $name has no SKILL.md"
    status=1
    continue
  fi

  front=$(awk 'NR == 1 && $0 != "---" { exit } NR > 1 && $0 == "---" { exit } NR > 1 { print }' "$file")

  if ! grep -qx "name: $name" <<< "$front"; then
    echo "::error file=$file::front matter must say name: $name"
    status=1
  fi
  if ! grep -qE '^description: .{20,}' <<< "$front"; then
    echo "::error file=$file::front matter needs a description of when to use the skill"
    status=1
  fi
done

exit "$status"
