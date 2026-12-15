# What the e2e hosts assume

The e2e VMs run the real `vendors/` and `linux/` code. Where a profile needs a
GPU, only the vendor's driver is fake, with stand-ins for the daemons and pods
that hold it, shaped like those on real hosts. Every behaviour they fake is a
row here. **Status** as in [fakehost's table](../internal/fakehost/ASSUMPTIONS.md):
`docs`, `tested` or `unverified`.

| # | Behaviour | Status | Source |
|---|---|---|---|
| E1 | H100 SXM5 80GB is PCI `10de:2330` and H200 SXM 141GB is `10de:2335`, class `0x0302` (3D controller). | tested (H100), docs (H200) | [10de:2330](https://pci-ids.ucw.cz/read/PC/10de/2330), [10de:2335](https://pci-ids.ucw.cz/read/PC/10de/2335), [the driver matches class 3D](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/nvidia/nv-pci-table.c#L48-L55); an HGX H100 SXM5 host lists eight `10de:2330` class `0302` functions |
| E2 | An H100 SXM5 80GB's `Model` line reads `NVIDIA H100 80GB HBM3`. gpuzap only prints it. | tested | `nvidia-smi --query-gpu=name` on an HGX H100 SXM5 host, driver 580.159 |
| E3 | An H200 SXM 141GB's `Model` line reads `NVIDIA H200`. | unverified | |
| E4 | `/proc/driver/nvidia/gpus/<bdf>/information` has the driver's layout (vendors/nvidia N1), and the GPU with `Device Minor` *N* is `/dev/nvidiaN`, 195:*N*; `/dev/nvidiactl` is 195:255. | docs | [nv-procfs.c, information](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/nvidia/nv-procfs.c#L128-L185), [nv-chardev-numbers.h](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/common/inc/nv-chardev-numbers.h#L29-L40) |
| E5 | A reset refuses while any process other than `nvidia-persistenced` has the GPU open or mapped. | docs | vendors/nvidia N4, fakehost A2 |
| E6 | A reset clears a fault that a reset fixes; a GPU that stays broken keeps failing `nvidia-smi --query-gpu=uuid` after it. | unverified | vendors/nvidia N6 |
| E7 | arm64 runs the module only with ACPI off: with ACPI, the kernel reads a PCI root bus's `sysdata` as a `pci_config_window`, which a software bus has none of. x86 reads it as a `pci_sysdata`, as VMD gives it. | docs | arm64 `acpi_pci_bus_find_domain_nr` [in 6.6](https://github.com/torvalds/linux/blob/v6.6/arch/arm64/kernel/pci.c#L72-L79) and [in 7.0](https://github.com/torvalds/linux/blob/v7.0/drivers/pci/pci-acpi.c#L1556-L1563), [x86 `pci_sysdata`](https://github.com/torvalds/linux/blob/v6.6/arch/x86/include/asm/pci.h#L15-L30), [VMD's root bus](https://github.com/torvalds/linux/blob/v6.6/drivers/pci/controller/vmd.c#L911) |

The fake driver is `roles/fake_nvidia`: a kernel module that puts PCI functions
with NVIDIA's ids on a software root bus and makes `/dev/nvidiaN` and the
driver's procfs files, plus an `nvidia-smi` shim. The shim answers only the two
calls gpuzap makes (vendors/nvidia N4, N6); its messages are made up, and gpuzap
reads only its exit status and the UUID. The module's test controls live in
`/proc/fake_nvidia/<minor>/`: `reset`, `resets` and `health` (`ok`,
`unhealthy`, or `broken`, which a reset does not clear).
