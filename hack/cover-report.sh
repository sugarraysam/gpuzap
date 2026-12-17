#!/bin/sh
# Usage: hack/cover-report.sh DIR
# Merges what each tier under DIR covered (unit and emulator: the unit tests;
# kernel; e2e) and prints, per package, the share of statements each covers
# and all of them together, as Markdown. Writes DIR/cover.out, cover.html,
# index.html (the coverage page) and coverage.json, the total as a shields.io
# endpoint badge.
set -eu
dir=$1
dirs() { find "$@" -name 'covmeta.*' -exec dirname {} \; 2>/dev/null | sort -u | paste -sd, -; }
blocks() { go tool covdata textfmt -i="$1" -o "$2"; }

all=
for tier in unit kernel e2e; do
	case $tier in
	unit) in=$(dirs "$dir/unit" "$dir/emulator") ;;
	*) in=$(dirs "$dir/$tier") ;;
	esac
	if [ -n "$in" ]; then
		blocks "$in" "$dir/$tier.out"
		all=${all:+$all,}$in
	else
		echo "mode: set" >"$dir/$tier.out"
	fi
done
blocks "$all" "$dir/cover.out"
go tool cover -html="$dir/cover.out" -o "$dir/cover.html"
go tool cover -func="$dir/cover.out" | awk '$1 == "total:" {
	p = $3 + 0
	color = p >= 90 ? "brightgreen" : p >= 80 ? "green" : p >= 70 ? "yellowgreen" : p >= 60 ? "yellow" : "red"
	printf "{\"schemaVersion\": 1, \"label\": \"coverage\", \"message\": \"%s\", \"color\": \"%s\"}\n", $3, color
}' >"$dir/coverage.json"

go run ./hack/coverpage "$dir" "$(git rev-parse --short HEAD 2>/dev/null || true)"
