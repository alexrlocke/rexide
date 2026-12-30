#!/bin/sh
# Installs the latest rexide release.
#   curl -fsSL https://raw.githubusercontent.com/alexrlocke/rexide/main/install.sh | sh
# REXIDE_VERSION=v0.2.0 picks a release, and PREFIX sets where it goes (default
# ~/.local): the binary in bin, and the Lua files and plugins in share/rexide.
# This is the layout of make install, and rexide setup relies on it.
set -eu

repo="alexrlocke/rexide"
# minisign public key that release tarballs are signed with
pubkey="RWQQJtWxf34KVgDlKtZD/NvjreDG28UlVyhgKwQwZ5r3DQCwq5TkI3F5"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=macos ;;
  *) echo "rexide: unsupported OS $(uname -s)" >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=x86_64 ;;
  arm64 | aarch64) arch=aarch64 ;;
  *) echo "rexide: unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac

name="rexide-$arch-$os"
prefix="${PREFIX:-$HOME/.local}"
bindir="$prefix/bin"
share="$prefix/share/rexide"
if [ -n "${REXIDE_VERSION:-}" ]; then
  base="https://github.com/$repo/releases/download/$REXIDE_VERSION"
else
  base="https://github.com/$repo/releases/latest/download"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "downloading $name"
curl -fsSL -o "$tmp/$name.tar.gz" "$base/$name.tar.gz"
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt"

expected=$(awk -v f="$name.tar.gz" '$2 == f { print $1 }' "$tmp/checksums.txt")
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmp/$name.tar.gz" | awk '{ print $1 }')
else
  actual=$(shasum -a 256 "$tmp/$name.tar.gz" | awk '{ print $1 }')
fi
if [ -z "$expected" ] || [ "$expected" != "$actual" ]; then
  echo "rexide: checksum mismatch for $name.tar.gz" >&2
  exit 1
fi

# The checksum only catches a broken download; the signature shows the
# tarball came from a rexide release. Checked when minisign is installed.
if command -v minisign >/dev/null 2>&1; then
  curl -fsSL -o "$tmp/$name.tar.gz.minisig" "$base/$name.tar.gz.minisig"
  if ! minisign -V -q -P "$pubkey" -m "$tmp/$name.tar.gz"; then
    echo "rexide: signature check failed for $name.tar.gz" >&2
    exit 1
  fi
  echo "signature verified"
else
  echo "note: install minisign to also verify the release signature"
fi

tar -xzf "$tmp/$name.tar.gz" -C "$tmp"
mkdir -p "$bindir" "$share"
# Replace only what a release contains. The binary is removed first, because it
# may be running, or be a link to another install.
for d in "$tmp/$name/share/rexide"/*; do
  rm -rf "${share:?}/$(basename "$d")"
  cp -R "$d" "$share/"
done
rm -f "$bindir/rexide"
cp "$tmp/$name/bin/rexide" "$bindir/rexide"

echo "installed $bindir/rexide"
echo "editor plugins: $share/nvim and $share/vim"
for tool in rg bat; do
  command -v "$tool" >/dev/null 2>&1 || echo "note: install $tool for better results; rexide works without it"
done
case ":$PATH:" in
  *":$bindir:"*) ;;
  *) echo "note: $bindir is not on your PATH" ;;
esac
echo "next: rexide setup && rex config reload"
