#!/bin/sh
# Installs orc, the CLI of ORC (the Open Runtime for Creatives), from its GitHub
# releases: https://github.com/layerai/orc/releases
#
#   curl -fsSL https://opencreativeruntime.com/install.sh | sh
#
# It downloads the release archive for this OS and CPU, checks it against the
# release's checksums.txt, and puts the one binary in ORC_INSTALL_DIR. It needs
# no root, no package manager and no toolchain.
#
#   ORC_VERSION      a release such as 0.8.0 (default: the latest)
#   ORC_INSTALL_DIR  where orc goes (default: ~/.local/bin)
#
# Everything is inside main, so a download cut short runs nothing.

set -eu

repo="layerai/orc"

say() {
  printf 'orc-install: %s\n' "$*" >&2
}

fail() {
  say "$*"
  exit 1
}

need() {
  command -v "$1" > /dev/null 2>&1 || fail "needs $1, which is not installed"
}

sha256() {
  if command -v sha256sum > /dev/null 2>&1; then
    sha256sum "$1" | cut -d ' ' -f 1
  elif command -v shasum > /dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d ' ' -f 1
  else
    fail "needs sha256sum or shasum to check the download"
  fi
}

main() {
  need curl
  need tar
  need uname

  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) fail "this script installs on macOS and Linux; for $(uname -s), download orc from https://github.com/$repo/releases" ;;
  esac

  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    arm64 | aarch64) arch=arm64 ;;
    *) fail "no orc release for $(uname -m); with Go 1.27 or newer: go install github.com/$repo/cmd/orc@latest" ;;
  esac

  version="${ORC_VERSION:-}"
  if [ -z "$version" ]; then
    # The latest release's page redirects to its tag: .../releases/tag/v0.8.0.
    # The repository also releases its SDK, tagged sdk/v...; if that is the
    # latest, take the newest orc tag from the releases feed instead. The feed
    # is a page, not GitHub's API, so it has no limit of 60 calls an hour per
    # address, which machines behind one address share.
    latest=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") ||
      fail "could not find the latest release of $repo"
    tag="${latest#*/releases/tag/}"
    case "$tag" in
      v[0-9]*) version="$tag" ;;
      *)
        feed=$(curl -fsSL "https://github.com/$repo/releases.atom") ||
          fail "could not list the releases of $repo"
        version=$(printf '%s\n' "$feed" | sed -n 's|.*/releases/tag/\(v[0-9][^"]*\)".*|\1|p' | head -n 1)
        [ -n "$version" ] || fail "found no orc release in $repo"
        ;;
    esac
  fi
  version="${version#v}"
  case "$version" in
    [0-9]*.[0-9]*.[0-9]*) ;;
    *) fail "not a release version: $version" ;;
  esac

  dir="${ORC_INSTALL_DIR:-$HOME/.local/bin}"
  archive="orc_${version}_${os}_${arch}.tar.gz"
  base="https://github.com/$repo/releases/download/v$version"

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT

  say "downloading orc $version for $os/$arch"
  curl -fsSL -o "$tmp/$archive" "$base/$archive" || fail "could not download $base/$archive"
  curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" || fail "could not download $base/checksums.txt"

  want=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
  [ -n "$want" ] || fail "checksums.txt has no line for $archive"
  got=$(sha256 "$tmp/$archive")
  [ "$want" = "$got" ] || fail "checksum mismatch for $archive: want $want, got $got"

  tar -xzf "$tmp/$archive" -C "$tmp" orc
  mkdir -p "$dir"
  # Replace rather than overwrite, so a running orc keeps its file.
  cp "$tmp/orc" "$dir/.orc.new"
  chmod 755 "$dir/.orc.new"
  mv -f "$dir/.orc.new" "$dir/orc"

  say "installed $("$dir/orc" --version) in $dir/orc"

  case ":$PATH:" in
    *":$dir:"*) ;;
    *)
      say "$dir is not on your PATH. Add it, for example in your shell's profile:"
      say "  export PATH=\"$dir:\$PATH\""
      ;;
  esac
}

main "$@"
