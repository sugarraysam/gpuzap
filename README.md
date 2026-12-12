# gpuzap

Cordon, drain and reset GPUs on a Linux host, the way `kubectl` cordons and
drains nodes.

| kubectl | gpuzap |
|---|---|
| Node | GPU (`gpu.Device`) |
| Pod on a node | process holding `/dev/nvidiaN` (`gpu.Holder`) |
| `cordon` | new opens of the GPU fail with `EBUSY` (an eBPF cgroup device program); gpuzap's own reset is exempt. The cordons a drain or reset takes are leased while it runs, so a gpuzap that dies fails open |
| `drain` | cordon, stop the systemd units holding the GPU, refuse if a workload holds it |
| `uncordon` | reopen the GPU and restart the stopped units |
| — | `reset`: drain the GPU and every GPU that resets with it, reset, check health, uncordon |

## Try it

The `nvidia` backend lists any NVIDIA GPU and resets HGX Hopper (H100, H200);
it is not yet proven on hardware. The `fakenvidia` emulator stands in for an
NVIDIA HGX machine; [its assumptions](vendors/fakenvidia/ASSUMPTIONS.md) each
link to a source.

```bash
make build
export GPUZAP_VENDOR=fakenvidia
./bin/gpuzap emulator init --model h100
./bin/gpuzap get gpus
./bin/gpuzap emulator hold gpu3 --container 4f1c2a --command python
./bin/gpuzap get holders gpu3
./bin/gpuzap reset gpu3            # refused: a workload holds gpu3
./bin/gpuzap reset gpu5            # cordon, evict dcgm, reset, uncordon
```

## Requirements

The Linux libraries need root, Linux 6.6 or later with BTF, and cgroup v2.

## Use it as a library

Every package outside `internal/` is public API and follows semver once tagged
`v1`. Everything under any `internal/` directory may change at any time.

| Package | What you get |
|---|---|
| [`gpu`](gpu) | The interfaces: `Device`, `DeviceLister`, `HolderFinder`, `Cordoner`, `UnitManager`, `ContainerManager`, `Locker`, `Host`. |
| [`drain`](drain) | Cordon, drain, uncordon and reset on any `gpu.Host`. |
| [`linux`](linux) | `NewHost`: a `gpu.Host` built from your `DeviceLister` and the Linux libraries below. |
| [`linux/cordon`](linux/cordon) | `gpu.Cordoner`: an eBPF cgroup device program and a pinned map. |
| [`linux/holders`](linux/holders) | `gpu.HolderFinder`: BPF task iterators find every open file and mapping of the device number. |
| [`linux/units`](linux/units) | `gpu.UnitManager`: systemd over D-Bus. |
| [`linux/containers`](linux/containers) | A `Runtime` interface for the node's Kubernetes container runtime: which pod a holder's container belongs to, and `StopContainer`. Implemented for [containerd](linux/containers/containerd) and [CRI-O](linux/containers/crio) over CRI. |
| [`linux/lock`](linux/lock) | `gpu.Locker`: an flock on `/run/gpuzap/lock`, so two runs never overlap. |
| [`vendors/nvidia`](vendors/nvidia) | `New()` returns a `gpu.Host` that lists GPUs from the driver's procfs files and resets HGX Hopper with `nvidia-smi` ([assumptions](vendors/nvidia/ASSUMPTIONS.md)). |
| [`vendors/amd`](vendors/amd) | `New()` returns that vendor's `gpu.Host`; device discovery is not written yet. |
| [`vendors/fakenvidia`](vendors/fakenvidia) | An emulated NVIDIA host for your own tests. |

A new vendor, in tree or out, is a `gpu.DeviceLister` plus a `gpu.UnitPolicy`
handed to `linux.NewHost`; see [vendors/README.md](vendors/README.md). Replace
any embedded field of `linux.Host` to swap one part, such as the cordon.

## License

Apache-2.0, see [LICENSE](LICENSE). The BPF C sources (`*.bpf.c`) are dual MIT/GPL-2.0, because
the kernel only lets GPL-compatible programs read its structs.
