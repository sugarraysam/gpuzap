#!/bin/sh
# Usage: hack/cover-report.sh DIR
# Merges what each tier under DIR covered (unit and emulator: the unit tests;
# kernel; e2e) and prints, per package, the share of statements each covers
# and all of them together, as Markdown. Writes DIR/cover.out, cover.html and
# coverage.json, the total as a shields.io endpoint badge.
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

{
	echo "| Package | Statements | Unit | Kernel | E2E | All |"
	echo "|---|---:|---:|---:|---:|---:|"
	awk '
	FNR == 1 { tier = FILENAME; sub(/.*\//, "", tier); sub(/\.out$/, "", tier); if (tier == "cover") tier = "all"; next }
	{
		split($1, a, ":"); pkg = a[1]; sub(/\/[^\/]*$/, "", pkg); sub(/^github\.com\/sugarraysam\/gpuzap\/?/, "", pkg)
		if (pkg == "") pkg = "."
		key = tier SUBSEP $1
		if (!(key in seen)) { seen[key] = 1; stmts[tier, pkg] += $2; total[tier] += $2; pkgs[pkg] = 1 }
		if ($3 > 0 && !(key in hit)) { hit[key] = 1; cov[tier, pkg] += $2; covered[tier] += $2 }
	}
	function pct(c, s) { return s ? sprintf("%.1f%%", 100 * c / s) : "-" }
	END {
		for (p in pkgs)
			printf "| `%s` | %d | %s | %s | %s | **%s** |\n", p, stmts["all", p], pct(cov["unit", p], stmts["all", p]), pct(cov["kernel", p], stmts["all", p]), pct(cov["e2e", p], stmts["all", p]), pct(cov["all", p], stmts["all", p]) | "sort"
		close("sort")
		printf "| **Total** | %d | %s | %s | %s | **%s** |\n", total["all"], pct(covered["unit"], total["all"]), pct(covered["kernel"], total["all"]), pct(covered["e2e"], total["all"]), pct(covered["all"], total["all"])
	}' "$dir/unit.out" "$dir/kernel.out" "$dir/e2e.out" "$dir/cover.out"
}
