#!/bin/sh
# Usage: hack/cover-unit.sh DIR PKGS
# Runs the unit tests, with and without the emulator, recording what they
# cover of PKGS in DIR/unit and DIR/emulator. Tests that need root skip.
set -eu
dir=$1
pkgs=$2
for tier in unit emulator; do
	mkdir -p "$dir/$tier"
	tags=
	[ "$tier" = emulator ] && tags=emulator
	out=$(cd "$dir/$tier" && pwd)
	GOCOVERDIR=$out go test -tags "$tags" -cover -coverpkg="$pkgs" ./... -args -test.gocoverdir="$out" >/dev/null
done
