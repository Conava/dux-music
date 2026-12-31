#!/usr/bin/env bash
# Usage: scripts/set-version.sh X.Y.Z
# Sets the release version everywhere the repo states it. pin-release.yml runs it before tagging.
set -euo pipefail

version=${1#v}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "usage: $0 X.Y.Z" >&2; exit 2; }
cd "$(dirname "$0")/.."

n='[0-9]+\.[0-9]+\.[0-9]+'
sed -i -E "s/(baseVersion = \")$n/\1$version/" flake.nix
sed -i -E "/^BASE_VERSION=/s/,$n\)$/,$version)/" core/Makefile
sed -i -E "s/Release $n\"/Release $version\"/; s/badge\/release-$n-/badge\/release-$version-/" README.md
sed -i -E "s#(dux-music/releases/download/v)$n(/dux-music-)$n#\1$version\2$version#" distro/flatpak/dev.duxlabs.music.json

metainfo=assets/dev.duxlabs.music.metainfo.xml
grep -q "<release version=\"$version\"" "$metainfo" ||
    sed -i "s#^  <releases>#&\n    <release version=\"$version\" date=\"$(date -u +%F)\" />#" "$metainfo"
