#!/bin/sh
# Cuts a gpuzap release in two steps, each run by a maintainer:
#   release.sh pr  VERSION  open a PR that adds VERSION's section to CHANGELOG.md
#   release.sh tag VERSION  once that PR is merged, sign and push the tag
# VERSION is vX.Y.Z[-pre], or patch, minor, major or auto to bump the latest tag.
# release.sh preview VERSION prints the section a release PR would add.
# release.sh notes VERSION prints VERSION's CHANGELOG.md section, for CI.
set -eu

die() {
	echo "release: $*" >&2
	exit 1
}

cliff() {
	top=$(git rev-parse --show-toplevel)
	common=$(cd "$(git rev-parse --git-common-dir)" && pwd)
	# A linked worktree's .git points into the common git dir, so mount both
	# at the paths git expects.
	docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp \
		-v "$top:$top" -v "$common:$common" -w "$top" \
		--entrypoint git-cliff "${CLIFF_IMAGE:?}" "$@"
}

semver='^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'

resolve() {
	case $1 in
	auto) cliff --bumped-version ;;
	patch | minor | major) cliff --bumped-version --bump "$1" ;;
	*) echo "$1" ;;
	esac
}

notes() {
	awk -v h="## [${1#v}]" '
		index($0, h) == 1 { on = 1; next }
		on && /^## \[/ { exit }
		on { print }
	' CHANGELOG.md
}

cmd=${1:-}
usage="usage: release.sh pr|tag|preview|notes VERSION"
[ $# -eq 2 ] || die "$usage"
version=$2

case $cmd in
pr)
	[ -z "$(git status --porcelain)" ] || die "the worktree is dirty"
	git fetch -q origin main --tags
	version=$(resolve "$version")
	echo "$version" | grep -Eq "$semver" || die "$version is not vX.Y.Z[-pre]"
	git rev-parse -q --verify "refs/tags/$version" >/dev/null && die "$version is already tagged"
	git switch -q -c "release-$version" origin/main
	if [ -f CHANGELOG.md ]; then
		# git-cliff --prepend would put the section above the header.
		cliff --unreleased --tag "$version" --strip all >CHANGELOG.new
		awk -v f=CHANGELOG.new '
			!done && /^## \[/ { while ((getline l < f) > 0) print l; print ""; done = 1 }
			{ print }
		' CHANGELOG.md >CHANGELOG.tmp
		mv CHANGELOG.tmp CHANGELOG.md
		rm CHANGELOG.new
	else
		cliff --tag "$version" --output CHANGELOG.md
	fi
	[ -n "$(notes "$version")" ] || die "no feat, fix or perf commit since the latest tag"
	git add CHANGELOG.md
	git commit -q -m "chore(gpuzap) release $version"
	git push -q -u origin "release-$version"
	gh pr create --fill --body "Adds the $version section to CHANGELOG.md. Edit it here; once merged, run \`make tag VERSION=$version\`."
	;;
tag)
	echo "$version" | grep -Eq "$semver" || die "$version is not vX.Y.Z[-pre]"
	git fetch -q origin main --tags
	git show origin/main:CHANGELOG.md | awk -v h="## [${version#v}]" 'index($0, h) == 1 { f = 1 } END { exit !f }' ||
		die "CHANGELOG.md on origin/main has no $version section; run make release-pr first"
	git tag -s -m "gpuzap $version" "$version" origin/main
	git push origin "refs/tags/$version"
	;;
notes)
	out=$(notes "$version")
	[ -n "$out" ] || die "CHANGELOG.md has no $version section"
	printf '%s\n' "$out"
	;;
preview)
	cliff --unreleased --tag "$(resolve "$version")" --strip header
	;;
*) die "$usage" ;;
esac
