#!/bin/sh
# Regenerates the keyboard layout snapshot from the JetKVM firmware source. Use `make layouts`.
#
#   layouts.sh <ref> <out-dir>
#
# <ref> is a jetkvm/kvm tag, branch or commit, such as release/0.5.11. The layout tables are fetched
# into a throwaway directory (a shallow, sparse checkout of just the UI's layout files, about 300 KB),
# turned into JSON by generate.mjs, and the directory is deleted. Needs git and node 24 or newer.
set -eu

ref=${1:?usage: layouts.sh <ref> <out-dir>}
out=${2:?usage: layouts.sh <ref> <out-dir>}
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)

src=$(mktemp -d "${TMPDIR:-/tmp}/jkvm-layouts.XXXXXX")
trap 'rm -rf "$src"' EXIT INT TERM

export GIT_TERMINAL_PROMPT=0
git init -q "$src"
git -C "$src" remote add origin https://github.com/jetkvm/kvm.git
git -C "$src" sparse-checkout set --no-cone /ui/src/keyboardLayouts.ts /ui/src/keyboardLayouts/ /ui/src/keyboardMappings.ts
git -C "$src" fetch -q --depth 1 --filter=blob:none origin "$ref"
sha=$(git -C "$src" rev-parse 'FETCH_HEAD^{commit}')
git -C "$src" -c advice.detachedHead=false checkout -q FETCH_HEAD

# The fetched files are code from another project, so run them with filesystem access to only what
# they need. The working directory is ours, never the downloaded tree.
cd "$here"
node --disable-warning=ExperimentalWarning \
  --permission --allow-fs-read="$src" --allow-fs-read="$here" --allow-fs-write="$out" \
  "$here/generate.mjs" "$src" "$ref" "$sha" "$out"
