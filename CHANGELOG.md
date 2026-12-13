# Changelog

Notable changes to gpuzap, newest first. Versions follow
[Semantic Versioning](https://semver.org); before v1.0.0 a minor version may
break the public API.

## [0.1.0-alpha.1] - 2026-12-13

### Added

- drain: time each phase of a run; the CLI prints them ([#54](https://github.com/sugarraysam/gpuzap/pull/54))

### Fixed

- vendors/nvidia: skip excluded GPUs, reset by PCI address while the UUID is unknown ([#52](https://github.com/sugarraysam/gpuzap/pull/52))
- restore the host when a drain or reset is interrupted ([#53](https://github.com/sugarraysam/gpuzap/pull/53))

## [0.1.0-alpha] - 2026-12-13

The first prerelease. gpuzap cordons, drains and resets one GPU on a
multi-GPU Linux host (6.6 or later, with BTF and cgroup v2) without
disturbing the other GPUs' workloads. The `nvidia` backend resets HGX Hopper
(H100, H200) but is not yet proven on hardware; `fakenvidia` emulates an HGX
host to try it on. Each release ships static linux/amd64 and linux/arm64
binaries, signed with cosign and with an SBOM.

### Added

- gpu package: Device, Holder, Cordoner, UnitManager and Host interfaces ([#8](https://github.com/sugarraysam/gpuzap/pull/8))
- linux packages: eBPF cordon and BPF iterator holders in C, systemd units, NewHost ([#9](https://github.com/sugarraysam/gpuzap/pull/9))
- vendors: nvidia and amd hosts, fakenvidia emulator, private skeleton ([#10](https://github.com/sugarraysam/gpuzap/pull/10))
- drain: cordon, drain, uncordon and reset on any gpu.Host ([#11](https://github.com/sugarraysam/gpuzap/pull/11))
- kubectl-style CLI: get, cordon, uncordon, drain, reset, emulator ([#12](https://github.com/sugarraysam/gpuzap/pull/12))
- lease the cordons of a running drain or reset ([#17](https://github.com/sugarraysam/gpuzap/pull/17))
- vendors/nvidia: list GPUs from procfs, reset HGX Hopper with nvidia-smi ([#18](https://github.com/sugarraysam/gpuzap/pull/18))
- linux/containers: find a holder's pod and stop containers over CRI ([#21](https://github.com/sugarraysam/gpuzap/pull/21))
- drain: stop the Kubernetes containers holding a GPU, not their pods ([#22](https://github.com/sugarraysam/gpuzap/pull/22))
- drain: evict every pod on the GPU by default, keep the vendor's daemons by command ([#25](https://github.com/sugarraysam/gpuzap/pull/25))
- lock: --lock-timeout, and say when a run waits for another ([#38](https://github.com/sugarraysam/gpuzap/pull/38))

### Fixed

- serialize concurrent runs on a host ([#15](https://github.com/sugarraysam/gpuzap/pull/15))
- cordon: prune exemptions left by a crashed run ([#16](https://github.com/sugarraysam/gpuzap/pull/16))
