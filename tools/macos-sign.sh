#!/bin/sh
# Seals Omnitalon.app in the archive that tools/build.sh made, and writes the archive again. On a Mac, with Go.
# Usage: tools/macos-sign.sh <version> <archive in> <archive out>
# The signature is ad hoc: it names nobody and costs nothing. Without the seal, macOS calls a downloaded application damaged
# and offers no way to open it.
set -eu

version="${1:?usage: tools/macos-sign.sh <version> <archive in> <archive out>}"
in="${2:?archive in}"
out="${3:?archive out}"

cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tar -xzf "$in" -C "$work"
stage="$work/omnitalon-$version"
codesign --force --sign - --timestamp=none "$stage/Omnitalon.app"
codesign --verify --strict --verbose=2 "$stage/Omnitalon.app"
codesign --display --verbose=2 "$stage/Omnitalon.app"

# The signature changed files of the application: their digests too.
(cd "$stage" && find . -type f ! -name files.sha256 | sort | sed 's|^\./||' | xargs shasum -a 256 >files.sha256)
mkdir -p "$(dirname "$out")"
go run ./tools/pack "$out" "omnitalon-$version" "$(git show -s --format=%ct HEAD)" "$stage=."
shasum -a 256 "$out"
