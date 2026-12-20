# Changelog

Notable changes to gpuzap, newest first. Versions follow
[Semantic Versioning](https://semver.org); before v1.0.0 a minor version may
break the public API.

## [0.1.0-alpha.4] - 2026-12-20

### Added

- release: one make release command does PR, merge, tag and publish ([#132](https://github.com/sugarraysam/gpuzap/pull/132))
- schema: JSON Schemas for get --json, from its Go types ([#133](https://github.com/sugarraysam/gpuzap/pull/133))
- state: one /run/gpuzap/state.json replaces stopped/, evicted/ and modules/ ([#134](https://github.com/sugarraysam/gpuzap/pull/134))

## [0.1.0-alpha.3] - 2026-12-20

### Added

- gates: decide behaviour on the kernel and driver version ([#85](https://github.com/sugarraysam/gpuzap/pull/85))
- drain: see nvidia_drm hold the GPUs, unload it with --unload-modules ([#88](https://github.com/sugarraysam/gpuzap/pull/88))
- --log-level: log what a run does through log/slog, on stderr ([#104](https://github.com/sugarraysam/gpuzap/pull/104))
- --json: get prints JSON, logs and errors are JSON lines ([#105](https://github.com/sugarraysam/gpuzap/pull/105))
- reset: HGX B300, one GPU alone ([#108](https://github.com/sugarraysam/gpuzap/pull/108))
- reset: HGX B200, one GPU alone ([#120](https://github.com/sugarraysam/gpuzap/pull/120))
- exit codes: refused, reset failed, uncordon failed, lock timeout ([#125](https://github.com/sugarraysam/gpuzap/pull/125))
- drain: Reset drains, resets and uncordons under one lock ([#126](https://github.com/sugarraysam/gpuzap/pull/126))
- reset --drain: drain, reset and uncordon under one lock ([#127](https://github.com/sugarraysam/gpuzap/pull/127))

### Fixed

- find a holder's container or unit above its own cgroup ([#74](https://github.com/sugarraysam/gpuzap/pull/74))
- uncordon: bring back what started without a cordoned GPU ([#89](https://github.com/sugarraysam/gpuzap/pull/89))
- get gpus: check a cordoned GPU's health exempt from the cordon ([#90](https://github.com/sugarraysam/gpuzap/pull/90))
- uncordon: have nvidia-persistenced reopen GPUs after a reset of all of them ([#98](https://github.com/sugarraysam/gpuzap/pull/98))
- reset: wait for a reset left running by a killed gpuzap ([#100](https://github.com/sugarraysam/gpuzap/pull/100))
- uncordon: name the pods still in the kubelet's back-off ([#101](https://github.com/sugarraysam/gpuzap/pull/101))
- coverage page: a summary per package and tier, linked to the source ([#103](https://github.com/sugarraysam/gpuzap/pull/103))
- drain: find the pods of k3s and RKE2 nodes through their embedded containerd ([#107](https://github.com/sugarraysam/gpuzap/pull/107))
- uncordon: leave running a pod that holds its GPUs again ([#109](https://github.com/sugarraysam/gpuzap/pull/109))
- uncordon: load the modules a drain unloaded before starting units and pods ([#113](https://github.com/sugarraysam/gpuzap/pull/113))
- get gpus: name a B300 from its PCI id, not the driver's Unknown ([#116](https://github.com/sugarraysam/gpuzap/pull/116))
- drain: say the container runtime is down when it cannot tie a container to its pod ([#117](https://github.com/sugarraysam/gpuzap/pull/117))
- containers: refuse a node that runs more than one container runtime ([#129](https://github.com/sugarraysam/gpuzap/pull/129))
- reset: a run that holds the host lock ends only when done ([#130](https://github.com/sugarraysam/gpuzap/pull/130))

### Performance

- reset, get gpus: check the GPUs' health all at once ([#99](https://github.com/sugarraysam/gpuzap/pull/99))

## [0.1.0-alpha.2] - 2026-12-19

### Added

- gates: decide behaviour on the kernel and driver version ([#85](https://github.com/sugarraysam/gpuzap/pull/85))
- drain: see nvidia_drm hold the GPUs, unload it with --unload-modules ([#88](https://github.com/sugarraysam/gpuzap/pull/88))
- --log-level: log what a run does through log/slog, on stderr ([#104](https://github.com/sugarraysam/gpuzap/pull/104))
- --json: get prints JSON, logs and errors are JSON lines ([#105](https://github.com/sugarraysam/gpuzap/pull/105))
- reset: HGX B300, one GPU alone ([#108](https://github.com/sugarraysam/gpuzap/pull/108))
- reset: HGX B200, one GPU alone ([#120](https://github.com/sugarraysam/gpuzap/pull/120))

### Fixed

- find a holder's container or unit above its own cgroup ([#74](https://github.com/sugarraysam/gpuzap/pull/74))
- uncordon: bring back what started without a cordoned GPU ([#89](https://github.com/sugarraysam/gpuzap/pull/89))
- get gpus: check a cordoned GPU's health exempt from the cordon ([#90](https://github.com/sugarraysam/gpuzap/pull/90))
- uncordon: have nvidia-persistenced reopen GPUs after a reset of all of them ([#98](https://github.com/sugarraysam/gpuzap/pull/98))
- reset: wait for a reset left running by a killed gpuzap ([#100](https://github.com/sugarraysam/gpuzap/pull/100))
- uncordon: name the pods still in the kubelet's back-off ([#101](https://github.com/sugarraysam/gpuzap/pull/101))
- coverage page: a summary per package and tier, linked to the source ([#103](https://github.com/sugarraysam/gpuzap/pull/103))
- drain: find the pods of k3s and RKE2 nodes through their embedded containerd ([#107](https://github.com/sugarraysam/gpuzap/pull/107))
- uncordon: leave running a pod that holds its GPUs again ([#109](https://github.com/sugarraysam/gpuzap/pull/109))
- uncordon: load the modules a drain unloaded before starting units and pods ([#113](https://github.com/sugarraysam/gpuzap/pull/113))
- get gpus: name a B300 from its PCI id, not the driver's Unknown ([#116](https://github.com/sugarraysam/gpuzap/pull/116))
- drain: say the container runtime is down when it cannot tie a container to its pod ([#117](https://github.com/sugarraysam/gpuzap/pull/117))

### Performance

- reset, get gpus: check the GPUs' health all at once ([#99](https://github.com/sugarraysam/gpuzap/pull/99))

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
