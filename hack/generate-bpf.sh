#!/bin/sh
# Runs inside $(BPF_IMAGE) from `make generate`, with the repo mounted at /src.
set -eu

export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -qq -y --no-install-recommends clang-18 llvm-18 libbpf-dev linux-libc-dev >/dev/null

export GOTOOLCHAIN=local GOFLAGS=-buildvcs=false
export BPF2GO_CC=clang-18 BPF2GO_STRIP=llvm-strip-18 BPF2GO_INCLUDE="/usr/include/$(uname -m)-linux-gnu"
go generate ./...
