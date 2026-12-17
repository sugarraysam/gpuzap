# What the e2e hosts assume

The e2e VMs run the real `vendors/` and `linux/` code. Where a profile needs a
GPU, only the vendor's driver is fake, with stand-ins for the daemons and pods
that hold it, shaped like those on real hosts. Every behaviour they fake is a
row here. **Status** as in [fakehost's table](../internal/fakehost/ASSUMPTIONS.md):
`docs`, `tested` or `unverified`.

| # | Behaviour | Status | Source |
|---|---|---|---|
| E1 | H100 SXM5 80GB is PCI `10de:2330` and H200 SXM 141GB is `10de:2335`, class `0x0302` (3D controller). | tested | [10de:2330](https://pci-ids.ucw.cz/read/PC/10de/2330), [10de:2335](https://pci-ids.ucw.cz/read/PC/10de/2335), [the driver matches class 3D](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/nvidia/nv-pci-table.c#L48-L55); an HGX H100 SXM5 host lists eight `10de:2330` class `0302` functions, an HGX H200 host lists eight `10de:2335` class `0302` functions and four `10de:22a3` NVSwitches |
| E2 | An H100 SXM5 80GB's `Model` line reads `NVIDIA H100 80GB HBM3`. gpuzap only prints it. | tested | `nvidia-smi --query-gpu=name` on an HGX H100 SXM5 host, driver 580.159 |
| E3 | An H200 SXM 141GB's `Model` line reads `NVIDIA H200`. | tested | `/proc/driver/nvidia/gpus/<bdf>/information` and `nvidia-smi --query-gpu=name` on an HGX H200 host, driver 580.159 |
| E4 | `/proc/driver/nvidia/gpus/<bdf>/information` has the driver's layout (vendors/nvidia N1), and the GPU with `Device Minor` *N* is `/dev/nvidiaN`, 195:*N*; `/dev/nvidiactl` is 195:255. | tested | [nv-procfs.c, information](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/nvidia/nv-procfs.c#L128-L185), [nv-chardev-numbers.h](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/common/inc/nv-chardev-numbers.h#L29-L40), vendors/nvidia N1 and N3 |
| E5 | A reset refuses while any process other than `nvidia-persistenced` has the GPU open or mapped. | tested | vendors/nvidia N4, fakehost A2 |
| E6 | A reset clears a fault that a reset fixes; a GPU that stays broken keeps failing `nvidia-smi --query-gpu=uuid` after it. | unverified | vendors/nvidia N6 |
| E7 | arm64 runs the module only with ACPI off: with ACPI, the kernel reads a PCI root bus's `sysdata` as a `pci_config_window`, which a software bus has none of. x86 reads it as a `pci_sysdata`, as VMD gives it. | docs | arm64 `acpi_pci_bus_find_domain_nr` [in 6.6](https://github.com/torvalds/linux/blob/v6.6/arch/arm64/kernel/pci.c#L72-L79) and [in 7.0](https://github.com/torvalds/linux/blob/v7.0/drivers/pci/pci-acpi.c#L1556-L1563), [x86 `pci_sysdata`](https://github.com/torvalds/linux/blob/v6.6/arch/x86/include/asm/pci.h#L15-L30), [VMD's root bus](https://github.com/torvalds/linux/blob/v6.6/drivers/pci/controller/vmd.c#L911) |
| E8 | NVIDIA's host units: `nvidia-persistenced` is `Type=forking` with no `Restart=` (an HGX host's drop-in runs it with `--user root --persistence-mode --verbose`); `nvidia-fabricmanager` is `Type=forking` with a `PIDFile=`, started by a script; `nvidia-dcgm` runs `nv-hostengine -n` with `Restart=on-abort` and is aliased `dcgm.service`. | tested | [persistenced's unit](https://github.com/NVIDIA/nvidia-persistenced/blob/7f37246c503fb460f7b8f90b2c7e9c73a4d0e88d/init/systemd/nvidia-persistenced.service.template#L31-L34), [DCGM's unit](https://github.com/NVIDIA/DCGM/blob/6ef20c75d2ef92f627d8c0bfec5cbf4adf3435bf/config-files/systemd/nvidia-dcgm.service.in#L16-L36); all three on an HGX H100 host, driver 580, distribution packages differ: an HGX H200 host's `nvidia-persistenced` has `Restart=always` and runs `--user nvidia-persistenced`, and DCGM runs in a pod |
| E9 | `nvidia-persistenced` and `nv-hostengine` hold every GPU open; Fabric Manager holds none (only NVSwitch and NVLink devices). `nvidia-persistenced` also holds `/dev/nvidiactl`; `nv-hostengine` also `/dev/nvidiactl`, `/dev/nvidia-uvm` and `/dev/nvidia-caps` files. | tested | an HGX H100 host's holders, driver 580, the same on an HGX H200 host, driver 580.159, where DCGM runs in a pod |
| E10 | `nvidia-persistenced` and DCGM skip a GPU whose open fails (a cordoned one) and keep the rest; a DCGM started while a GPU is cordoned never opens it. | tested | an HGX H200 host, driver 580.159 (fakehost A10) |
| E11 | A GPU node's kubelet uses the systemd cgroup driver, on containerd or CRI-O, so a container's processes live in `kubepods.slice/…/cri-containerd-<id>.scope` or `…/crio-<id>.scope`, or in a `container` cgroup below it when crun runs them. | tested | [cgroup drivers](https://kubernetes.io/docs/setup/production-environment/container-runtimes/#cgroup-drivers) and [containerd's `SystemdCgroup`](https://kubernetes.io/docs/setup/production-environment/container-runtimes/#containerd-systemd); holders' cgroups on an HGX H100 node, CRI-O 1.31 and kubelet 1.31; containerd 2.4 with runc and CRI-O 1.36 with crun in these VMs |
| E12 | NVIDIA's device plugin gives a container that asks for `nvidia.com/gpu: 1` that GPU's `/dev/nvidiaN` and `/dev/nvidiactl`, and the kubelet keeps the GPU for the pod's life. | docs | [the plugin's device specs](https://github.com/NVIDIA/k8s-device-plugin/blob/0d4fcb466492f3c841d5c4196bf6b2a74aa82be0/internal/plugin/server.go#L572-L596), [the kubelet's device manager](https://kubernetes.io/docs/concepts/extend-kubernetes/compute-storage-net/device-plugins/) |
| E13 | On a node run by the GPU Operator, its device plugin (`nvidia-device-plugin`, DaemonSet `nvidia-device-plugin-daemonset`) and DCGM exporter (`dcgm-exporter`, DaemonSet `nvidia-dcgm-exporter`) each hold every GPU open, each pod labelled `app: <DaemonSet>`; a standalone DCGM pod (`nv-hostengine`) and monitoring agents may too. | tested | the operator's [device plugin](https://github.com/NVIDIA/gpu-operator/blob/8b81defb9d7d92761c2dc55dda10c9aed7f12171/assets/state-device-plugin/0500_daemonset.yaml) and [DCGM exporter](https://github.com/NVIDIA/gpu-operator/blob/8b81defb9d7d92761c2dc55dda10c9aed7f12171/assets/state-dcgm-exporter/0800_daemonset.yaml) DaemonSets; holders on an HGX H100 node, GPU Operator with the host's driver |
| E14 | Those pods, restarted while a GPU is cordoned, skip it and hold the rest. | unverified | |
| E15 | A reset the driver fails makes `nvidia-smi --gpu-reset` exit non-zero and leaves the GPU as it was; the fake's `fail-reset` health control makes the next reset fail that way. | unverified | |
| E16 | The driver reports its version in `/proc/driver/nvidia/version`, whose first line is `NVRM version: NVIDIA UNIX Open Kernel Module for <arch>  <version>  Release Build  (<builder>)  <date>`. `fake_nvidia` takes the version as a parameter; it is named `fake_nvidia`, so `/sys/module/nvidia/version` is absent and gpuzap reads the procfs file. | docs | [`nv_procfs_read_version`](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/4dbb564094c7a73fe222b9b010d7782638643c65/kernel-open/nvidia/nv-procfs.c#L233), vendors/nvidia N14 |
| E17 | `nvidia_drm` loaded with `modeset=1` takes a kernel hold on every GPU, which a reset counts before 595.44.02 and does not from it; unloaded, it drops the hold. The fake `nvidia_drm` takes and drops that hold through `fake_nvidia`, which the reset refuses while it is held; the shim then prints `In use by another client`. | docs | vendors/nvidia N9, N14, N15 |
| E18 | `nvidia-smi --persistence-mode=1 -i <id>` asks a running `nvidia-persistenced` to open the GPU, without a restart. The shim and `gpu-hold`'s persona do this over a request file and SIGUSR1, standing in for the daemon's RPC socket. | docs | vendors/nvidia N16 |
| E19 | `nvidia-smi --query-gpu=uuid -i <id>` opens the GPU, so on a cordoned one it exits 6 with `No devices were found` unless the caller is exempt from the cordon; the shim opens the device file to do the same. | tested | vendors/nvidia N6 |
| E20 | k3s and RKE2 run their embedded containerd at `/run/k3s/containerd/containerd.sock`, not containerd's default socket. `hgx-k8s-containerd-k3s` runs the standalone containerd at that address: gpuzap only talks CRI over the socket. | tested | [k3s's containerd address](https://github.com/k3s-io/k3s/blob/bd06c36787743a1c805f7b8dcc216d4daac6bb08/pkg/agent/run_linux.go#L15); the socket on an RKE2 node with eight B300 GPUs |
| E21 | An HGX B300 SXM6 is PCI `10de:3182`, and its `Model` line reads `Unknown` on driver 580. | tested | vendors/nvidia N19; `/proc/driver/nvidia/gpus/<bdf>/information` and `nvidia-smi -L` on an HGX B300 host, driver 580.178 |

The fake driver is `roles/fake_nvidia`: a kernel module that puts PCI functions
with NVIDIA's ids on a software root bus and makes `/dev/nvidiaN` and the
driver's procfs files, plus an `nvidia-smi` shim. The shim answers only the two
calls gpuzap makes (vendors/nvidia N4, N6); its messages are made up, and gpuzap
reads only its exit status and the UUID. The module's test controls live in
`/proc/fake_nvidia/<minor>/`: `reset`, `resets` and `health` (`ok`,
`unhealthy`, or `broken`, which a reset does not clear).

`roles/nvidia_host_daemons` installs units shaped like E8 that run `gpu-hold`
(`e2e/internal/gpuhold`) under each daemon's name, so the kernel's comm is
theirs: `nvidia-persiste` (15 bytes), `nv-hostengine`, `nv-fabricmanager`.

`roles/kubernetes` runs a single-node k3s on containerd, at its own address or k3s's (E20), or CRI-O (E11), with
Cilium as its pod network, and
`roles/gpu_device_plugin` stands in for the vendor's device plugin with
[generic-device-plugin](https://github.com/squat/generic-device-plugin),
offering the same resource and device files (E12).

`roles/nvidia_gpu_operator_layout` runs those pods (E13) as DaemonSets of
`gpu-hold` under each command's name.
