#!/bin/sh
# Runs inside $(BPF_IMAGE) from `make generate`, with the repo mounted at /src.
set -eu

apt-get update -qq
apt-get install -qq -y --no-install-recommends clang-18 llvm-18 libbpf-dev linux-libc-dev >/dev/null

cd /src/linux/cordon
GOPACKAGE=cordon /src/bin/linux/bpf2go -cc clang-18 -strip llvm-strip-18 -tags linux \
	-target bpfel -type device cordon cordon.bpf.c -- -I"/usr/include/$(uname -m)-linux-gnu"

cd /src/linux/holders
GOPACKAGE=holders /src/bin/linux/bpf2go -cc clang-18 -strip llvm-strip-18 -tags linux \
	-target bpfel -type record holders holders.bpf.c -- -I"/usr/include/$(uname -m)-linux-gnu"
