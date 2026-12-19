# gpuzap

[![ci](https://github.com/sugarraysam/gpuzap/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sugarraysam/gpuzap/actions/workflows/ci.yml?query=branch%3Amain)
[![coverage](https://img.shields.io/endpoint?url=https%3A%2F%2Fsugarraysam.github.io%2Fgpuzap%2Fcoverage.json)](https://sugarraysam.github.io/gpuzap/)
[![Go Reference](https://pkg.go.dev/badge/github.com/sugarraysam/gpuzap.svg)](https://pkg.go.dev/github.com/sugarraysam/gpuzap)

Cordon, drain and reset GPUs on a Linux host, the way `kubectl` cordons and
drains nodes.

| kubectl | gpuzap |
|---|---|
| Node | GPU (`gpu.Device`) |
| Pod on a node | process holding `/dev/nvidiaN` (`gpu.Holder`) |
| `cordon` | new opens of the GPU fail with `EBUSY` (an eBPF cgroup device program); gpuzap's own reset is exempt. The cordons a drain takes are leased while it runs, so a gpuzap that dies fails open |
| `drain` | cordon, stop the systemd units and the Kubernetes containers that hold the GPU, keep the vendor's daemons, refuse if anything else holds it |
| `uncordon` | reopen the GPU; the last uncordon starts the stopped units and restarts the stopped containers, so they open every GPU |
| — | `reset`: reset drained GPUs and check their health; they stay cordoned until `uncordon`. It refuses, changing nothing, a GPU that is not drained, or one that resets together with a GPU not named |

## Install

gpuzap is one static binary for Linux on amd64 or arm64. Take it from
[Releases](https://github.com/sugarraysam/gpuzap/releases) and check it
was built by this repository's release workflow from a signed tag:

```bash
v=v0.1.0-alpha arch=amd64   # or arm64
base=https://github.com/sugarraysam/gpuzap/releases/download/$v
curl -fsSLO "$base/gpuzap_linux_$arch" -O "$base/checksums.txt" -O "$base/checksums.txt.sigstore.json"
cosign verify-blob checksums.txt --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/sugarraysam/gpuzap/.github/workflows/release.yml@refs/tags/$v" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --ignore-missing -c checksums.txt
sudo install -m 0755 "gpuzap_linux_$arch" /usr/local/bin/gpuzap
```

`gh attestation verify gpuzap_linux_$arch --repo sugarraysam/gpuzap` checks
its build provenance instead of cosign. Each binary has an SPDX SBOM next to
it, and `gpuzap completion bash|zsh|fish` prints shell completions.

## Use it

On the GPU host, as root:

```bash
gpuzap get gpus                    # each GPU: state, model, PCI address, reset group
gpuzap get host                    # kernel, driver, and the version gates that apply
gpuzap get holders gpu3            # who holds gpu3, and what a drain does with each
gpuzap cordon gpu3                 # new opens of gpu3 fail; running workloads keep it
gpuzap drain gpu3                  # also stop what holds it; refuse if anything else does
gpuzap reset gpu3                  # reset and check health; gpu3 stays cordoned
gpuzap uncordon gpu3               # reopen gpu3; the last uncordon starts what the drain stopped
```

Each command does one thing and refuses when it cannot, so a script chains
them and decides what to do on failure from the [exit code](#exit-codes):

```bash
gpuzap drain gpu3 && gpuzap reset gpu3 && gpuzap uncordon gpu3
```

`reset --drain` runs that chain under one hold of the host lock, so no
other run slips in between, and takes `drain`'s flags. It undoes what it
can when it stops: a drain that refuses or fails uncordons the GPUs this
run cordoned, which restarts what it stopped, and resets nothing; a failed
reset leaves the GPUs cordoned. A GPU that was cordoned before the run
stays cordoned if the run stops, and is uncordoned after a good reset.

```bash
gpuzap reset gpu3 --drain --evict-pods all
```

`--after-reset` runs a command with `sh -c` after a good reset, while the
GPUs are still cordoned and before `--drain` uncordons them, for example to
record the reset before any workload can open the GPUs again. It gets the
GPUs in `GPUZAP_GPUS`, `GPUZAP_UUIDS` and `GPUZAP_PCI_ADDRESSES`,
space-separated in the same order, and runs for up to
`--after-reset-timeout` (30 seconds by default). Its output is logged. It
holds the host lock, so a `gpuzap` command in it that takes the lock waits
for it. If it fails, the GPUs stay cordoned:

```bash
gpuzap reset gpu3 --drain --evict-pods all \
  --after-reset 'logger -t gpu-reset "reset $GPUZAP_UUIDS"'
```

Results, such as `get`'s tables, go to stdout. What a run does goes to stderr
as log records (`log/slog` text, one `key=value` line each), at `info` and
above by default; `--log-level debug` adds each phase and how long it took,
`--log-level warn` keeps only what needs attention:

```console
$ gpuzap drain gpu3
time=2026-12-15T10:00:00.120Z level=INFO msg=cordoned gpu=gpu3
time=2026-12-15T10:00:00.410Z level=INFO msg="evicting unit" unit=nvidia-dcgm.service
time=2026-12-15T10:00:01.950Z level=INFO msg=drained gpu=gpu3
time=2026-12-15T10:00:01.951Z level=INFO msg=took total=1.831s phases.lock=1ms phases.cordon=12ms phases.drain=1.818s
```

`--json` makes both parseable: `get` prints JSON on stdout, and the log
records, a failure included, are JSON lines on stderr (durations in
nanoseconds):

```bash
gpuzap get gpus --json | jq -r '.[] | select(.cordoned) | .name'
gpuzap get holders gpu3 --json | jq '.[] | select(.on_drain == "block")'
gpuzap get host --json | jq -r '.driver.version'
gpuzap drain gpu3 --json 2> >(jq -c 'select(.level == "ERROR")')
```

`all` stands for every GPU, and a GPU can be named by its name, UUID or PCI
address. `gpuN` is `/dev/nvidiaN`, which need not be nvidia-smi's index N (PCI
order): a script names GPUs by UUID or PCI address. The `nvidia` backend lists
any NVIDIA GPU and resets HGX Hopper (H100, H200) and HGX Blackwell (B200, B300),
tried on HGX H100 and H200 hosts with driver 580 and Linux 6.12 and an HGX B300
host with driver 580 and Linux 6.8; B200 follows NVIDIA's docs and is not yet
tried on a host. A model gpuzap does not know is listed,
cordoned and drained, but never reset.

## Kubernetes pods

A GPU on a Kubernetes node is held by containers of pods. A pod holding the
GPU refuses the drain unless `--evict-pods` picks it: `all`, or a label
selector. `drain` then stops the container through the node's container
runtime (containerd, the one k3s and RKE2 embed, or CRI-O, over its CRI socket), and never
touches a pod on another GPU:

```bash
gpuzap get holders gpu3 --evict-pods all   # pod ml/trainer-0 container trainer: evict
gpuzap drain gpu3 --evict-pods all         # ml/trainer-1 on gpu5 keeps running
```

gpuzap stops the container; it does not evict or delete the pod. The pod
stays bound to the node and keeps its GPUs, so the scheduler gives gpu3 to
no one else during the reset. The kubelet restarts the container in place;
while gpu3 is cordoned the restart fails with `EBUSY` and backs off, and
once gpu3 is uncordoned the next restart lands on it again. The cost is a
short `CrashLoopBackOff` and up to the kubelet's maximum back-off (5 minutes
by default) before the pod runs again.

The vendor's daemons stay, wherever they run: a reset tolerates them, and
stopping the GPU Operator's driver container would unload the driver for
every GPU. gpuzap keeps them by process name (`nvidia-persistenced`,
`nv-fabricmanager`), and refuses to stop a container that runs one. Nothing
else may stay: the reset fails while any other process holds the GPU.

A pod restarts in place under `restartPolicy: Always`, and under
`OnFailure` when its process exits non-zero. Otherwise it ends, and a Job
may replace it on another node. With a label selector, `--evict-pods`
stops only matching pods, and any other pod holding the GPU refuses the
drain; `--keep-pods` leaves matching pods running, for a drain that does not
reset. To move pods off a GPU for good, evict them through the API server
instead.

A device plugin restarted under the cordon advertises one GPU fewer, so the
node's allocatable drops until the last uncordon. Take the node out of
anything that acts on that, such as scheduling or health automation, before
the drain.

`get holders` finds a holder by the device number its file refers to. A pod
that requests no GPU can still hold every one through device nodes of its
own `/dev`, which `fuser /dev/nvidia0` does not see.

## Uncordon

A daemon or a container that starts while a GPU is cordoned opens the
others and runs without that one, even once it is uncordoned. So the units
and containers a drain stopped come back only at the last uncordon, once no
GPU is cordoned:

- the units a drain stopped start again;
- the pod containers a drain stopped, which the kubelet restarted under the
  cordon, are stopped once more, so the kubelet starts them with every GPU.
  A pod in back-off is left to its next start, which waits for the end of
  the kubelet's back-off: up to 5 minutes by default, after a drain of every
  GPU where each restart failed. `uncordon` names such pods; deleting one
  starts it at once;
- `nvidia-persistenced` is not restarted, which would touch every GPU: while
  it runs, every uncordon asks it to open each uncordoned GPU it does not
  hold with `nvidia-smi --persistence-mode=1 -i <uuid>`, even when a reset
  under a full cordon left it holding none.

## Kernel modules

Some holders are not processes. With `nvidia-drm` loaded with `modeset=1`,
the kernel holds every GPU, and NVIDIA drivers before 595.44.02 refuse a
reset while it does. `get holders` shows it as `[nvidia_drm]`, and `drain`
and `reset` refuse, naming it, unless `drain --unload-modules` unloads it.
The last `uncordon`, once no GPU is cordoned, loads it again with the same
parameters:

```bash
gpuzap get host                             # which gates apply to this driver
gpuzap drain gpu3 --unload-modules && gpuzap reset gpu3 && gpuzap uncordon gpu3
```

While the module is out it is out for every GPU: a container started then
whose spec lists `/dev/dri` devices gets none. The last `uncordon` loads it
before it starts units and pods again, so they see the nodes.

A reset moves the GPU to the end of the driver's device list, and loading
`nvidia-drm` numbers `/dev/dri/card*` and `renderD*` in that order: the
reset GPU gets the last nodes, and the GPUs after it shift down.
`/dev/nvidiaN` and `nvidia-smi` indices stay. CUDA never opens `/dev/dri`,
so CUDA workloads see no change. A graphics, EGL or Vulkan container
created later from a CDI spec written before the reset gets another GPU's
nodes until the spec's owner writes it again; gpuzap leaves CDI specs alone.

A host that runs only CUDA needs neither `nvidia-drm` nor `modeset=1`.
Without them nothing holds the GPUs, and no drain unloads a module.

## Exit codes

Each code has a short name, which the source uses too (`internal/cli/exit.go`).

| Code | Name | Meaning |
|---|---|---|
| 0 | `OK` | Done. |
| 1 | `ErrorGeneric` | Any other error; the log says what happened. |
| 2 | `ErrorUsage` | An unknown flag, or a GPU the host does not have. Nothing changed. |
| 3 | `ErrorRefused` | Stopped before resetting anything: a holder refused the drain, or the GPUs are not drained, not all of their reset group, or of a model gpuzap cannot reset. `drain` leaves its GPUs cordoned; `reset --drain` uncordons those it cordoned. |
| 4 | `ErrorReset` | The reset or the health check after it failed. The GPUs stay cordoned, in an unknown state. |
| 5 | `ErrorUncordon` | The uncordon failed. The GPUs may still be cordoned. |
| 6 | `ErrorAfterReset` | The GPUs reset, and the `--after-reset` command failed. The GPUs stay cordoned. |
| 7 | `ErrorLocked` | Another gpuzap run held the host lock past `--lock-timeout`. Nothing changed. |

## When a run fails or is interrupted

`drain` and `reset` stop on SIGINT, SIGTERM or SIGHUP, and either leaves the
GPUs cordoned: an interrupted drain keeps stopped what it stopped, and a GPU
whose reset was interrupted is in an unknown state. `reset --drain`
interrupted in its drain undoes it, as when the drain refuses; interrupted
in its reset or its `--after-reset` command, it leaves the GPUs cordoned. `gpuzap uncordon`
reopens them, and the last one starts the units gpuzap stopped. A second
signal exits at once.

A drain killed outright (SIGKILL, the OOM killer) cannot settle its cordons.
They are leased and lapse within 15 seconds, but the units it stopped stay
stopped: `gpuzap uncordon all` starts them again, and so does a reboot.
`uncordon` never starts a unit gpuzap did not stop.

A reset killed outright leaves its `nvidia-smi` running to the end of the
reset. It inherited the host lock, so the next run waits for it.

## What the rest of the node sees

gpuzap leaves the other GPUs' workloads running, but a drain touches what
serves every GPU of the node. Before running it on a production node:

- **Monitoring.** A drain stops DCGM, as a unit or a pod, for every GPU,
  until the last uncordon: 1 to 3 minutes for one GPU's drain, reset and
  uncordon. Anything that watches DCGM sees it go away, and a health
  monitor may act on that, cordon the node or remediate it. Take the node
  out of such automation first.
- **Back-off.** Each drain stops the containers of DaemonSets that hold
  every GPU, such as the device plugin and the DCGM exporter, and each
  restart under the cordon fails. The kubelet doubles a container's
  back-off on every failure, up to 5 minutes, and forgets it only after
  the container has run for 10 minutes
  ([kubelet](https://kubernetes.io/docs/concepts/workloads/pods/pod-lifecycle/#container-restarts)).
  A second drain of the node within those 10 minutes leaves the device
  plugin, and the node's allocatable GPUs, down for up to 5 minutes. Space
  resets of one node, or delete those pods to restart them at once.
- **Processes that start under the cordon.** A new process in a running
  container that holds several GPUs sees one fewer while one is cordoned;
  numbering by index then names other GPUs. A daemon started under the
  cordon numbers the GPUs it opened, which the DCGM exporter's `gpu`
  label shows, until it restarts; gpuzap restarts at the last uncordon
  those it stopped.
- **Processes that hold every GPU.** A host process that opened every
  GPU, such as a CUDA tool run with every GPU visible, refuses every GPU's
  drain until it exits.
- **`--unload-modules`.** While `nvidia-drm` is out, no container that
  lists `/dev/dri` nodes starts on any GPU of the node, and loading it
  again renumbers them (above). From driver 595.44.02 no drain needs it.

## What gpuzap leaves on the host

| Path | Holds |
|---|---|
| `/sys/fs/bpf/gpuzap` | The cordon program and its maps, pinned while a GPU is cordoned or a process exempt. The last uncordon unpins them and leaves the empty directory, which the runs lock to load and unload them. |
| `/run/gpuzap/lock` | The host lock, an empty file. It stays: removed while a run waits on it, a new run would lock a new file beside it. |
| `/run/gpuzap/stopped` | The units a drain stopped, until the last uncordon, which leaves the empty directory. |
| `/run/gpuzap/evicted` | The pod containers a drain stopped, until the last uncordon, which leaves the empty directory. |
| `/run/gpuzap/modules` | The kernel modules a drain unloaded, with their parameters, until the last uncordon, which leaves the empty directory. |

All of it is on bpffs or tmpfs, and a reboot clears it.

## Requirements

The Linux libraries need root, Linux 6.6 or later with BTF, and cgroup v2.

## Use it as a library

Every package outside `internal/` is public API and follows semver once tagged
`v1`. Everything under any `internal/` directory may change at any time.

| Package | What you get |
|---|---|
| [`gpu`](gpu) | The interfaces: `Device`, `DeviceLister`, `HolderFinder`, `Cordoner`, `UnitManager`, `ContainerManager`, `ModuleManager`, `Locker`, `DriverReader`, `Inspector`, `Host`. |
| [`drain`](drain) | Cordon, drain, uncordon and reset on any `gpu.Host`, or `Reset` with `ResetOptions.Drain` for all three under one hold of the host lock; a `PhaseObserver` times or traces each phase. |
| [`linux`](linux) | `NewHost`: a `gpu.Host` built from your `Vendor` (a `gpu.DeviceLister` and a `gpu.DriverReader`) and the Linux libraries below. |
| [`linux/cordon`](linux/cordon) | `gpu.Cordoner`: an eBPF cgroup device program and a pinned map. |
| [`linux/holders`](linux/holders) | `gpu.HolderFinder`: BPF task iterators find every open file and mapping of the device number. |
| [`linux/units`](linux/units) | `gpu.UnitManager`: systemd over D-Bus. |
| [`linux/containers`](linux/containers) | A `Runtime` interface for the node's Kubernetes container runtime: which pod a holder's container belongs to, and `StopContainer`. Implemented for [containerd](linux/containers/containerd) and [CRI-O](linux/containers/crio) over CRI. |
| [`linux/lock`](linux/lock) | `gpu.Locker`: an flock on `/run/gpuzap/lock`, so two runs never overlap. |
| [`linux/modules`](linux/modules) | `gpu.ModuleManager`: unloads a kernel module and loads it again with its parameters, recorded under `/run/gpuzap/modules`. |
| [`vendors/nvidia`](vendors/nvidia) | `New()` returns a `gpu.Host` that lists GPUs from the driver's procfs files and resets HGX Hopper with `nvidia-smi` ([assumptions](vendors/nvidia/ASSUMPTIONS.md)). |
| [`vendors/amd`](vendors/amd) | `New()` returns that vendor's `gpu.Host`; device discovery is not written yet. |

A new vendor, in tree or out, is a `linux.Vendor` (its devices and its driver)
plus a `gpu.HolderPolicy` handed to `linux.NewHost`; see [vendors/README.md](vendors/README.md). Replace
any embedded field of `linux.Host` to swap one part, such as the cordon.

## Testing

Each level fakes less than the one before it:

| Level | Runs | Fakes |
|---|---|---|
| `make test` | `drain` and the CLI against [`internal/fakehost`](internal/fakehost), on any OS | the whole `gpu.Host`, in userspace |
| `make test-kernel` | the `linux/` packages as root, in QEMU on each kernel from 6.6 | no GPU at all: `/dev/zero` and `/dev/full` stand in |
| `make e2e` | the release binary as root in Ubuntu QEMU VMs, through `vendors/` and `linux/` | at most the GPU driver, per kind of host ([e2e](e2e)) |

`make cover` runs all three with Go's coverage on and prints, per package, the
share of statements each level reaches and all of them together; it writes
`bin/cover/cover.html`. CI posts the same table in each run's summary, and on
`main` publishes the report to [GitHub Pages](https://sugarraysam.github.io/gpuzap/)
with the total behind the coverage badge.

## License

Apache-2.0, see [LICENSE](LICENSE). The BPF C sources (`*.bpf.c`) are dual MIT/GPL-2.0, because
the kernel only lets GPL-compatible programs read its structs. The e2e test
module (`e2e/roles/fake_nvidia`) is GPL-2.0 and never ships with gpuzap.
