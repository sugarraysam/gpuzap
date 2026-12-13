#!/bin/sh
# Fails if HEAD breaks the public API since $1, or since the latest v* tag.
# No v* tag yet means no API promised, so nothing to check.
set -eu

root=$(git rev-parse --show-toplevel)
tag=$(git describe --tags --abbrev=0 --match 'v*' 2>/dev/null || true)
if [ -z "$tag" ]; then
	echo "apidiff: no v* tag yet, nothing to compare against"
	exit 0
fi
base=$(git rev-parse --verify "${1:-$tag}^{commit}")
head=$(git rev-parse HEAD)

# go-apidiff checks commits out and go-git cannot open a linked worktree, so it
# runs in a throwaway clone.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git clone -q --no-local --no-checkout "$root" "$tmp"
git -C "$tmp" fetch -q "$root" "$base" "$head"
git -C "$tmp" checkout -q "$head"

echo "apidiff: $base..$head"
cd "$tmp"
go tool -modfile="$root/tools/go.mod" go-apidiff --print-compatible "$base" "$head"
