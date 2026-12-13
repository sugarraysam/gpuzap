# What vendors/nvidia assumes

Every driver behaviour this backend relies on, with the public source that
backs it. **Status** as in [fakenvidia's table](../../internal/fakenvidia/ASSUMPTIONS.md):
`docs`, `tested`, or `unverified`. Sources from the driver are at
open-gpu-kernel-modules 620.85.02.

| # | Behaviour | Status | Source |
|---|---|---|---|
| N1 | The driver makes one directory per GPU, `/proc/driver/nvidia/gpus/<domain:bus:slot.func>/`, and its `information` file has `Key: \t value` lines, among them `Model`, `GPU UUID`, `Bus Location`, `Device Minor` and `GPU Excluded`. While the driver does not know the UUID yet, 620 leaves the `GPU UUID` line out and 580 prints `GPU-????????-????-????-????-????????????`; gpuzap then names the GPU by its PCI address. | docs | [nv-procfs.c, information](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/nvidia/nv-procfs.c#L128-L185), [directory name](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/nvidia/nv-procfs.c#L1456-L1457), [580 placeholder UUID](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/6f322270add89c975ddbdf16460481c0ae577ad8/src/nvidia/arch/nvalloc/unix/src/osapi.c#L4884-L4889) |
| N2 | `/sys/bus/pci/devices/<address>/device` holds the PCI device id as `0x` and four hex digits. | docs | [sysfs-bus-pci ABI](https://www.kernel.org/doc/Documentation/ABI/testing/sysfs-bus-pci) |
| N3 | The GPU with `Device Minor` *N* is `/dev/nvidiaN`, major 195, minor *N*. | docs | fakenvidia A1 |
| N4 | `nvidia-smi --gpu-reset -i <id>` resets that one GPU, needs root and refuses while a process other than `nvidia-persistenced` holds it. `-i` takes a UUID or a PCI bus id (`domain:bus:device.function` in hex). | docs | [nvidia-smi `-r` and `-i`](https://docs.nvidia.com/deploy/nvidia-smi/index.html), fakenvidia A2 |
| N5 | HGX Hopper resets one GPU alone on bare metal, whatever Fabric Manager's state; leaving out `-i` resets every GPU and the NVSwitches. The HGX Hopper (GH100 SXM) device ids are H100 SXM5 80GB `10de:2330`, 64GB `2337`, 94GB `2339`, 96GB `2338`, H200 SXM `2335` and H800 SXM5 `2324`. | docs | [FM guide, Hopper and NVSwitch](https://docs.nvidia.com/datacenter/tesla/fabric-manager-user-guide/index.html#hopper-and-nvswitch), [GPU node triage, table 2](https://docs.nvidia.com/deploy/gpu-debug-guidelines/gpu-node-triage.html), [driver README device ids](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/README.md#L754-L768), [10de:2337](https://pci-ids.ucw.cz/read/PC/10de/2337), [10de:2338](https://pci-ids.ucw.cz/read/PC/10de/2338) |
| N6 | A healthy GPU answers `nvidia-smi --query-gpu=uuid --format=csv,noheader -i <uuid>` with its UUID and exit 0; one that fell off the bus or needs a reset makes it fail. | unverified | |
| N7 | `GPU Excluded: Yes` marks a GPU the driver excludes (`NVreg_ExcludedGpus`, `NVreg_ExcludeAllGpus`): every open of its device file fails with `EPERM`, so gpuzap does not list it. | docs | [exclusion](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/nvidia/nv-pci.c#L60-L95), [open refused](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/nvidia/nv.c#L1813-L1822) |

Any other model is listed, cordoned and drained, but has no reset group, so
gpuzap refuses to reset it until a row here says which GPUs reset with it.
