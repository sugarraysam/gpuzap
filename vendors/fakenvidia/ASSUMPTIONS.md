# What fakenvidia assumes

Every behaviour the emulator fakes is listed here with the public source that
backs it. **Status**: `docs` (a vendor or kernel document says so), `tested`
(a test in this repo checks it on a real kernel), or `unverified` (a guess that
needs real hardware). An `unverified` row must not decide anything important
until it changes status.

| # | Behaviour | Status | Source |
|---|---|---|---|
| A1 | GPU *N* is the character device `/dev/nvidiaN`, major 195, minor *N*. `/dev/nvidiactl` is 195:255. | docs | [devices.txt, major 195](https://github.com/torvalds/linux/blob/master/Documentation/admin-guide/devices.txt#L2571-L2575), [nv-chardev-numbers.h](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/common/inc/nv-chardev-numbers.h#L29-L40) |
| A2 | A reset refuses while any process has the GPU open, except `nvidia-persistenced`. | docs | [nvidia-smi `-r` requirements](https://docs.nvidia.com/deploy/nvidia-smi/index.html), [FM guide: persistenced may stay](https://docs.nvidia.com/datacenter/tesla/fabric-manager-user-guide/index.html#initializing-nvswitch-and-nvlink) |
| A3 | DCGM (`nvidia-dcgm.service`) must be stopped before a reset. | docs | [MIG guide, system considerations](https://docs.nvidia.com/datacenter/tesla/mig-user-guide/deployment-considerations.html#system-considerations) |
| A3b | DCGM keeps every GPU's device file open while it runs. | unverified | NVIDIA says DCGM holds driver handles, not which files. |
| A5 | HGX H100 resets one GPU alone. | docs | [FM guide, Hopper and NVSwitch](https://docs.nvidia.com/datacenter/tesla/fabric-manager-user-guide/index.html#hopper-and-nvswitch) |
| A6 | `nvidia-persistenced` stays running across a reset. | docs | [FM guide](https://docs.nvidia.com/datacenter/tesla/fabric-manager-user-guide/index.html#initializing-nvswitch-and-nvlink) |
| A7 | Fabric Manager stays running across a reset; stopping it loses fabric state. | docs | [FM guide](https://docs.nvidia.com/datacenter/tesla/fabric-manager-user-guide/index.html#initializing-nvswitch-and-nvlink) |
| A8 | PCI ID: H100 SXM5 80GB is `10de:2330`. | docs | [10de:2330](https://pci-ids.ucw.cz/read/PC/10de/2330) |
| A9 | Opening a cordoned device fails with `EBUSY`. | tested | [cgroup v2 device controller](https://docs.kernel.org/admin-guide/cgroup-v2.html#device-controller), [`linux/cordon` test](../../linux/cordon/cordon_linux_test.go) |
| A9b | A cordon with a lease lapses when nobody renews it, and the device opens again. | tested | [`linux/cordon` test](../../linux/cordon/cordon_linux_test.go) |
| A10 | A daemon that starts while some GPUs are cordoned opens the others and keeps running. | unverified | |
| A11 | PCI addresses and UUIDs are made up; nothing parses them. | n/a | |

## Not emulated

GPU settings across a reset. NVIDIA documents ECC mode and MIG mode as kept,
MIG instances as lost, and application clocks and power limit as volatile
([DCGM configuration](https://docs.nvidia.com/datacenter/dcgm/latest/user-guide/feature-overview.html#configuration),
[MIG guide, reset on Hopper](https://docs.nvidia.com/datacenter/tesla/mig-user-guide/getting-started-with-mig.html#gpu-reset-on-hopper-gpus)).
Persistence and compute mode are unclear. gpuzap does not save or restore
settings until hardware shows it must.
