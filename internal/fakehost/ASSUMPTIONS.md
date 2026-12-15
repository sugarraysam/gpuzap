# What fakehost assumes

Every behaviour the emulator fakes is listed here with the public source that
backs it. **Status**: `docs` (a vendor or kernel document says so), `tested`
(a test in this repo checks it on a real kernel, or it was seen on a real host,
which the source describes in generic terms), or `unverified` (a guess that
needs real hardware). An `unverified` row must not decide anything important
until it changes status.

| # | Behaviour | Status | Source |
|---|---|---|---|
| A1 | GPU *N* is the character device `/dev/nvidiaN`, major 195, minor *N*. `/dev/nvidiactl` is 195:255. | tested | [devices.txt, major 195](https://github.com/torvalds/linux/blob/master/Documentation/admin-guide/devices.txt#L2571-L2575), [nv-chardev-numbers.h](https://github.com/NVIDIA/open-gpu-kernel-modules/blob/f6913565e860631c94879f463d0f3e0a7e7da9e2/kernel-open/common/inc/nv-chardev-numbers.h#L29-L40), vendors/nvidia N3 |
| A2 | A reset refuses while any process has the GPU open, except `nvidia-persistenced`. | tested | [nvidia-smi `-r` requirements](https://docs.nvidia.com/deploy/nvidia-smi/index.html), [FM guide: persistenced may stay](https://docs.nvidia.com/datacenter/tesla/fabric-manager-user-guide/index.html#initializing-nvswitch-and-nvlink), an HGX H200 host, driver 580.159 (vendors/nvidia N4); a kernel client blocks it too (N9) |
| A3 | DCGM (`nvidia-dcgm.service`) must be stopped before a reset. | tested | [MIG guide, system considerations](https://docs.nvidia.com/datacenter/tesla/mig-user-guide/deployment-considerations.html#system-considerations), an HGX H200 host, driver 580.159: `nv-hostengine`, there in a pod, holds every GPU it watches, so the reset refuses (vendors/nvidia N4) until it stops |
| A3b | DCGM keeps every GPU's device file open while it runs. | tested | NVIDIA says DCGM holds driver handles, not which files; `nv-hostengine` holds every `/dev/nvidiaN`, `/dev/nvidiactl`, `/dev/nvidia-uvm` and two `/dev/nvidia-caps` files on an HGX H200 host, driver 580.159; e2e E9 on H100 |
| A5 | HGX H100 resets one GPU alone. | docs | [FM guide, Hopper and NVSwitch](https://docs.nvidia.com/datacenter/tesla/fabric-manager-user-guide/index.html#hopper-and-nvswitch) |
| A6 | `nvidia-persistenced` stays running across a reset. | tested | [FM guide](https://docs.nvidia.com/datacenter/tesla/fabric-manager-user-guide/index.html#initializing-nvswitch-and-nvlink), an HGX H200 host, driver 580.159; it loses the GPU if the reset runs under a cordon (A19) |
| A7 | Fabric Manager stays running across a reset; stopping it loses fabric state. | tested | [FM guide](https://docs.nvidia.com/datacenter/tesla/fabric-manager-user-guide/index.html#initializing-nvswitch-and-nvlink), an HGX H200 host, driver 580.159: Fabric Manager ran through each reset, and the GPU came back with fabric state `Completed` and all 18 NVLinks up |
| A8 | PCI ID: H100 SXM5 80GB is `10de:2330`. | docs | [10de:2330](https://pci-ids.ucw.cz/read/PC/10de/2330) |
| A9 | Opening a cordoned device fails with `EBUSY`. | tested | [cgroup v2 device controller](https://docs.kernel.org/admin-guide/cgroup-v2.html#device-controller), [`linux/cordon` test](../../linux/cordon/cordon_linux_test.go) |
| A9b | A cordon with a lease lapses when nobody renews it, and the device opens again. | tested | [`linux/cordon` test](../../linux/cordon/cordon_linux_test.go) |
| A10 | A daemon that starts while some GPUs are cordoned opens the others and keeps running. It does not open the cordoned GPU when that GPU is uncordoned; only a restart does. | tested | an HGX H200 host, driver 580.159: `nvidia-persistenced` (`device <bdf> - failed to open.`), DCGM, NVIDIA's device plugin (node allocatable dropped from 8 to 7), DCGM exporter and a monitoring agent; none opened the GPU after its uncordon until restarted |
| A11 | PCI addresses and UUIDs are made up; nothing parses them. | n/a | |
| A12 | The kubelet labels each container it creates with its pod's namespace, name and UID and the container's name, gives the pod sandbox the pod's own labels, and records the pod's `terminationGracePeriodSeconds` as an annotation. CRI lists all three. | docs | [label keys](https://github.com/kubernetes/kubernetes/blob/a47f1247a6227255a141502a548fde1828133c6f/staging/src/k8s.io/kubelet/pkg/types/labels.go#L21-L24), [`newPodLabels`, `newContainerLabels`](https://github.com/kubernetes/kubernetes/blob/a47f1247a6227255a141502a548fde1828133c6f/pkg/kubelet/kuberuntime/labels.go#L75-L105), [grace period annotation](https://github.com/kubernetes/kubernetes/blob/a47f1247a6227255a141502a548fde1828133c6f/pkg/kubelet/kuberuntime/labels.go#L125-L127) |
| A13 | CRI `StopContainer` sends the container's stop signal and kills it once the timeout passes; the pod stays. The kubelet restarts the stopped container in the same pod under `restartPolicy: Always`, and under `OnFailure` after a non-zero exit; otherwise the pod ends. | tested (Always) | [CRI `StopContainer`](https://github.com/kubernetes/kubernetes/blob/a47f1247a6227255a141502a548fde1828133c6f/staging/src/k8s.io/cri-api/pkg/apis/runtime/v1/api.proto#L68-L74), [restart policy](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#restart-policy), an HGX H200 host: every container a drain stopped came back in its pod |
| A14 | A restarted container keeps the devices the device plugin allocated to its pod, so it comes back on the same GPUs. | tested | [devicemanager reuses a restarting container's devices](https://github.com/kubernetes/kubernetes/blob/a47f1247a6227255a141502a548fde1828133c6f/pkg/kubelet/cm/devicemanager/manager.go#L609-L611), an HGX H200 host: a container a drain stopped came back on the same GPU UUID |
| A15 | A container restarted onto a cordoned GPU it was allocated fails to start, and the kubelet retries it with an exponential back-off (10 s doubling to 5 min, lower when the node's kubelet configures it). The emulator retries at uncordon instead. NVIDIA's runtime in CDI `auto` mode fails it with `failed to get device handle from UUID: Not Found` (exit 128, `StartError`). A process that starts in a running container skips an `EBUSY` GPU among several (vendors/nvidia N11). | tested | [container restarts](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#container-restarts), [configurable restart delay](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#configurable-container-restart-delay), an HGX H200 host, driver 580.159: back-off of 10, 20, 40 and 80 s, then a start at the first retry after the uncordon. Agents that open every GPU start at once without the cordoned one, so the kubelet does not back off for them; with every GPU cordoned they start with none, and the device plugin advertised 0 GPUs until they restarted after the uncordon |
| A16 | A container's own device program (runc and systemd attach one with `BPF_F_ALLOW_MULTI`) does not lift the cordon. | tested | [`linux/cordon` test](../../linux/cordon/cordon_linux_test.go) |
| A17 | The GPU Operator's driver container runs `nvidia-persistenced` and `nv-fabricmanager`, and stopping it unloads the driver for every GPU: its `SIGTERM` trap stops both daemons and removes the `nvidia` module. | docs | [starts persistenced](https://github.com/NVIDIA/gpu-driver-container/blob/7f473201285335081cb2e5f06a616b3619a37630/ubuntu22.04/nvidia-driver#L699), [starts Fabric Manager](https://github.com/NVIDIA/gpu-driver-container/blob/7f473201285335081cb2e5f06a616b3619a37630/ubuntu22.04/nvidia-driver#L742), [`SIGTERM` trap](https://github.com/NVIDIA/gpu-driver-container/blob/7f473201285335081cb2e5f06a616b3619a37630/ubuntu22.04/nvidia-driver#L800), [`_unload_driver`](https://github.com/NVIDIA/gpu-driver-container/blob/7f473201285335081cb2e5f06a616b3619a37630/ubuntu22.04/nvidia-driver#L398-L512) |
| A18 | The kernel truncates a process name to 15 bytes, so `nvidia-persistenced` shows as `nvidia-persiste`. | tested | [`TASK_COMM_LEN`](https://github.com/torvalds/linux/blob/v6.12/include/linux/sched.h#L306), `gpuzap get holders` on an HGX H200 host |
| A19 | A reset under a cordon leaves `nvidia-persistenced` without that GPU: it closes the GPU for the reset and cannot open it again, unless its cgroup is exempt from the cordon for the reset. | tested | vendors/nvidia N10 |
| A20 | The host reports a driver and a kernel version (`emulator init --driver --kernel`, 580.159.03 and 6.12.94 by default), and gpuzap's gates read them as vendors/nvidia does. | docs | vendors/nvidia N14 |

## Not emulated

GPU settings across a reset. NVIDIA documents ECC mode and MIG mode as kept,
MIG instances as lost, and application clocks and power limit as volatile
([DCGM configuration](https://docs.nvidia.com/datacenter/dcgm/latest/user-guide/feature-overview.html#configuration),
[MIG guide, reset on Hopper](https://docs.nvidia.com/datacenter/tesla/mig-user-guide/getting-started-with-mig.html#gpu-reset-on-hopper-gpus)).
On an HGX H200 host, driver 580.159, a reset kept ECC on, MIG off, compute mode
`Default`, the 700 W power limit and the application clocks; there they equal
the defaults, so a reset that restored defaults would look the same.
Persistence mode is lost only as A19 says. gpuzap does not save or restore
settings until hardware shows it must.

DRM nodes. The emulator has no `/dev/dri`, so the renumbering a reset causes
(vendors/nvidia N12) is not faked.
