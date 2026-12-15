#!/bin/sh
# Usage: [GOARCH=amd64|arm64] [COVER_DIR=dir COVER_PKGS=pkgs] hack/test-vm.sh KERNEL PACKAGE...
# Boots ghcr.io/cilium/ci-kernels:KERNEL in QEMU (HVF on macOS, KVM on Linux,
# TCG for a foreign GOARCH) and runs the packages' tests as root in it. With
# COVER_DIR, it records in COVER_DIR/KERNEL what they cover of COVER_PKGS.
# A kernel published only for amd64 (6.8) falls back to amd64 under TCG.
set -eu
kernel=$1
shift
image=ghcr.io/cilium/ci-kernels:$kernel
arch=$(go env GOARCH)
if ! docker manifest inspect "$image" | grep -q "\"architecture\": \"$arch\""; then
	echo "$image has no $arch build, using amd64" >&2
	arch=amd64
fi
work=bin/vm/$arch-$kernel
rm -rf "$work"
mkdir -p "$work/root/tests"

cid=$(docker create --platform "linux/$arch" "$image" /none)
trap 'docker rm "$cid" >/dev/null' EXIT
docker cp -q "$cid:/boot/vmlinuz" "$work/vmlinuz"

export CGO_ENABLED=0 GOOS=linux GOARCH="$arch"
go build -o "$work/root/init" ./hack/vminit
if [ -n "${COVER_DIR:-}" ]; then
	go test -c -cover -coverpkg="$COVER_PKGS" -o "$work/root/tests/" "$@"
	: >"$work/root/tests/cover"
else
	go test -c -o "$work/root/tests/" "$@"
fi
(cd "$work/root" && find . | cpio -o -H newc 2>/dev/null) | gzip >"$work/initramfs.gz"

case $arch in
amd64) qemu=qemu-system-x86_64 machine=q35 console=ttyS0 ;;
arm64) qemu=qemu-system-aarch64 machine=virt,gic-version=max console=ttyAMA0 ;;
esac
if [ "$arch" != "$(go env GOHOSTARCH)" ]; then
	accel="-accel tcg -cpu max"
elif [ "$(uname -s)" = Darwin ]; then
	accel="-accel hvf -cpu host"
elif [ -w /dev/kvm ]; then
	accel="-accel kvm -cpu host"
else
	accel="-accel tcg -cpu max"
fi

# shellcheck disable=SC2086 # accel is two flags
"$qemu" -machine "$machine" $accel -smp 2 -m 1G -nographic -no-reboot \
	-kernel "$work/vmlinuz" -initrd "$work/initramfs.gz" \
	-append "console=$console panic=-1 quiet" | tee "$work/console.log"
grep -q '^gpuzap-vm: PASS' "$work/console.log"
if [ -n "${COVER_DIR:-}" ]; then
	mkdir -p "$COVER_DIR/$kernel"
	tr -d '\r' <"$work/console.log" | grep '^gpuzap-vm: COVER ' | while read -r _ _ name data; do
		printf %s "$data" | base64 -d >"$COVER_DIR/$kernel/$name"
	done
fi
