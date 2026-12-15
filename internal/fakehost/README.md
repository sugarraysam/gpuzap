# fakehost

A fake `gpu.Host`, in userspace, for gpuzap's own tests and for trying gpuzap
without GPUs. It replaces the whole host behind gpuzap (devices, holders,
cordon, systemd units, containers, lock), not the driver or the kernel: none
of `linux/` or `vendors/` runs under it. Its one host today is an NVIDIA HGX
board; each GPU model is a package under `internal/nvidia/`. It is not part of the public API, and release binaries do not
include it: build the CLI with the `emulator` tag to drive it.
[ASSUMPTIONS.md](ASSUMPTIONS.md) lists each behaviour it fakes, with its source.

```bash
make build-emulator
export GPUZAP_VENDOR=fakehost
./bin/gpuzap-emulator emulator init --model h100
./bin/gpuzap-emulator get gpus
./bin/gpuzap-emulator emulator hold gpu3 --container 4f1c2a --command python
./bin/gpuzap-emulator reset gpu3            # refused: a workload holds gpu3
./bin/gpuzap-emulator reset gpu5            # cordon, evict dcgm, reset, uncordon
./bin/gpuzap-emulator emulator hold gpu3 --pod ml/trainer-0/trainer --labels app=trainer
./bin/gpuzap-emulator emulator fault gpu0 --broken
```
