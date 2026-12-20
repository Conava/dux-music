#!/usr/bin/env bash
# Usage: scripts/source-tarball.sh [--untracked] OUT PREFIX VERSION [COMMIT]
# Writes OUT, a .tar.gz of the source tree under PREFIX/ that builds offline: the tracked files, both submodules and
# the Go modules vendored at core/vendor. --untracked adds untracked files that aren't ignored, for local test builds
# only: a release must hold nothing the tag doesn't. The working tree stays as it is.
# The tarball has no .git, so it carries what git would tell a build: version.mk sets VERSION and COMMIT for
# `make build`, dux-qt-runtime-revision.cmake presets dux-qt-runtime's GIT_REVISION (cmake -C).
set -euo pipefail

untracked=false
if [ "${1-}" = --untracked ]; then
    untracked=true
    shift
fi
[ $# -eq 3 ] || [ $# -eq 4 ] || { echo "usage: $0 [--untracked] OUT PREFIX VERSION [COMMIT]" >&2; exit 2; }
out=$(realpath -m "$1")
prefix=$2
version=$3

cd "$(dirname "$0")/.."
commit=${4:-$(git rev-parse --short=8 HEAD)}
revision=$(git -C dux-qt-runtime rev-parse --short=8 HEAD)

# These end up in a sed expression, a Makefile and a CMake script.
safe() { [[ $1 =~ ^[A-Za-z0-9._+~-]{1,64}$ ]]; }
safe "$prefix" && [[ $prefix != .* ]] || { echo "PREFIX must be a plain directory name of letters, digits and ._+~-" >&2; exit 2; }
for value in "$version" "$commit" "$revision"; do
    safe "$value" || { echo "version and commit must be letters, digits and ._+~-, got '$value'" >&2; exit 2; }
done

tmp=$(mktemp -d)
trap 'rm -rf "$tmp" "$out.tmp"' EXIT

(cd core && go mod vendor -o "$tmp/vendor")
printf 'VERSION ?= %s\nCOMMIT ?= %s\n' "$version" "$commit" > "$tmp/version.mk"
printf 'set(GIT_REVISION "%s" CACHE STRING "")\n' "$revision" > "$tmp/dux-qt-runtime-revision.cmake"

# A file deleted in the working tree but not yet in the index would make tar fail, so only existing paths go in.
{
    git ls-files -z --recurse-submodules
    if $untracked; then git ls-files -z --others --exclude-standard; fi
} | while IFS= read -r -d '' f; do
    if [ -e "$f" ] || [ -L "$f" ]; then printf '%s\0' "$f"; fi
done | LC_ALL=C sort -zu > "$tmp/files"

# Same inputs, same bytes: fixed owner, order and timestamps.
fixed=(--owner=0 --group=0 --numeric-owner --mtime="@$(git log -1 --format=%ct)")
tar -cf "$tmp/src.tar" "${fixed[@]}" --null --no-recursion --transform "s,^,$prefix/,S" -T "$tmp/files"
tar -rf "$tmp/src.tar" "${fixed[@]}" --sort=name -C "$tmp" --transform "s,^,$prefix/,S" \
    version.mk dux-qt-runtime-revision.cmake
tar -rf "$tmp/src.tar" "${fixed[@]}" --sort=name -C "$tmp" --transform "s,^vendor,$prefix/core/vendor,S" vendor
mkdir -p "$(dirname "$out")"
gzip -n -c "$tmp/src.tar" > "$out.tmp"
mv "$out.tmp" "$out"
