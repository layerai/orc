#!/usr/bin/env bash
# Renders the site's images with headless Chrome: the PNG icons from
# site/icon.svg, favicon.ico from site/favicon.svg, and the social preview,
# og.png, from scripts/site-images/og.html.
# The output is committed, so run this only after changing one of the sources.
set -euo pipefail

cd "$(dirname "$0")/.."
src="$PWD/scripts/site-images"
out="$PWD/site"
chrome="${CHROME:-}"
if [ -z "$chrome" ]; then
  for c in "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" google-chrome chromium chromium-browser; do
    if command -v "$c" >/dev/null 2>&1 || [ -x "$c" ]; then chrome="$c"; break; fi
  done
fi
test -n "$chrome" || { echo "no Chrome found: set CHROME" >&2; exit 1; }

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# shot URL WIDTH HEIGHT FILE
shot() {
  # Light mode always, so the images do not depend on the system theme.
  "$chrome" --headless --disable-gpu --hide-scrollbars --force-device-scale-factor=1 \
    --blink-settings=preferredColorScheme=1 --default-background-color=00000000 --window-size="$2,$3" \
    --screenshot="$4" "$1" >/dev/null 2>&1
}

# icon SIZE FILE [square]
icon() {
  shot "file://$src/icon.html?size=$1${3:+&square}" "$1" "$1" "$2"
}

# favicon SIZE FILE
favicon() {
  shot "file://$src/icon.html?size=$1&src=favicon.svg" "$1" "$1" "$2"
}

shot "file://$src/og.html" 1200 630 "$out/og.png"
icon 180 "$out/apple-touch-icon.png" square
icon 192 "$out/icon-192.png"
icon 512 "$out/icon-512.png"
for size in 16 32 48; do
  favicon "$size" "$tmp/$size.png"
done

# favicon.ico holds the 16, 32 and 48 pixel PNGs as they are.
python3 - "$out/favicon.ico" "$tmp/16.png" "$tmp/32.png" "$tmp/48.png" <<'PY'
import struct, sys
images = [open(p, "rb").read() for p in sys.argv[2:]]
sizes = [16, 32, 48]
offset = 6 + 16 * len(images)
head = struct.pack("<HHH", 0, 1, len(images))
for size, data in zip(sizes, images):
    head += struct.pack("<BBBBHHII", size % 256, size % 256, 0, 0, 1, 32, len(data), offset)
    offset += len(data)
open(sys.argv[1], "wb").write(head + b"".join(images))
PY

for f in og.png apple-touch-icon.png icon-192.png icon-512.png; do
  printf '%s: ' "$f"; python3 -c 'import struct,sys; d=open(sys.argv[1],"rb").read(24); print("%dx%d" % struct.unpack(">II", d[16:24]))' "$out/$f"
done
