# Testing gpuzap

A reset either works, or it leaves the machine in a known, safe state:
the GPUs that might be in a bad state stay cordoned, everything else runs as
before, and nothing waits on a lease to lapse. gpuzap can't make a broken GPU
come back. What the tests prove is that every outcome is one of those, and that
a reset that should work does.

## Tiers

| Tier | What it runs | Command | When |
|---|---|---|---|
| Unit | `drain`, the vendors and the CLI against `fakenvidia` and fixtures | `make test` | every PR |
| Chaos | `TestResetChaos`: random machines, holders, faults and interrupts, checked against the invariants below | `go test ./drain -run TestResetChaos` | 100 runs per PR, 20 000 nightly |
| e2e, emulator | [`internal/e2e`](internal/e2e): the `gpuzap` binary, end to end | `make test-e2e` | every PR, and 200 resets in a row nightly |
| Root | eBPF and systemd on the runner's own kernel | `make test-root` | every PR |
| Kernel | `linux/...` as root in QEMU | `make test-kernel` | 6.6 to stable on amd64 per PR; 6.6 to mainline on amd64 and arm64 nightly |
| Hardware | `internal/e2e` on real NVIDIA GPUs | `make test-hw` | nightly, once a GPU runner is registered |

The [nightly](.github/workflows/nightly.yml) also runs every test ten times,
shuffled, under the race detector, and opens an issue when a scheduled run
fails.

## The invariants

`TestResetChaos` checks these after every reset, whatever the machine, the
holders, the faults and the moment an interrupt landed:

- The host lock is free, and no leased cordon is left behind.
- DCGM runs again.
- A GPU a workload holds is never reset.
- Nothing outside the reset group changes. No process is stopped unless it
  was evictable and held a GPU of the reset group.
- An evicted pod comes back, or waits in back-off for a GPU still cordoned.
- A reset that succeeds resets each group once and leaves every GPU healthy
  and as cordoned as it was before. A refused one undoes its cordons. A failed
  one leaves its group cordoned.
- A dry run changes nothing.

A failing run logs the command that replays it:
`GPUZAP_CHAOS_SEED=<seed> go test ./drain -run 'TestResetChaos/<n>$'`.

## Run the hardware suite on your machine

`make test-hw` runs `internal/e2e` as root against this machine's NVIDIA GPUs.
**It cordons and resets them: use a machine with no workloads.** It resets
the highest-numbered GPU, and holds `gpu0` open to check the reset leaves it
alone. It needs Linux 6.6 or later with BTF, cgroup v2, the NVIDIA driver and
`nvidia-smi`.

```bash
make test-hw RESETS=50
cat bin/e2e-report.md
```

A report from your hardware helps, even a single run. Open an issue with:

- `bin/e2e-report.md` and the test log
- the GPU model, driver version and kernel (`nvidia-smi -q | grep -E 'Product Name|Driver Version'`, `uname -r`)
- bare metal or VM, and how many GPUs

Strip hostnames, serial numbers and GPU UUIDs first.

The first hardware runs settle what no emulator can:

- A process that holds `/dev/nvidiaN` open, without `/dev/nvidiactl`, is
  enough to make `nvidia-smi --gpu-reset` refuse. The suite's workload does
  exactly that.
- A healthy GPU answers the UUID query after a reset
  ([N6](vendors/nvidia/ASSUMPTIONS.md)).
- In a VM, the reset is allowed at all: on Hopper NVSwitch systems that is up
  to the hypervisor, and a VM that refuses needs a restart instead
  ([NVIDIA's node triage guide](https://docs.nvidia.com/deploy/gpu-debug-guidelines/gpu-node-triage.html)).

## Hardware gpuzap can test on

| Machine | What it proves |
|---|---|
| Bare metal, or a VM that gets the whole HGX board with its NVSwitches | everything, Fabric Manager included |
| A VM with one GPU cut from an HGX host | single-GPU reset, cordon, drain, holders; not NVSwitch or Fabric Manager. Run the reset once by hand first: the hypervisor may block it |
| A container on a shared host | nothing: no root on the host, no eBPF, no reset |

About 10 GPU-hours a month covers the nightly: 20 minutes on one to eight
GPUs. If you can donate that on Hopper, Blackwell or AMD Instinct, please
open an issue.

## Register a GPU runner

The `hardware` job runs on a self-hosted runner labelled
`self-hosted, linux, gpu-nvidia`, once the repository variable
`NVIDIA_RUNNER` is `true`. It runs only on the schedule or by hand, never on
a pull request.

A self-hosted runner on a public repository runs whatever workflow reaches
it, and a pull request from a fork can edit a workflow to target it. So:

- Register it with `--ephemeral`, on a machine or VM that exists only for the
  run and holds no secrets.
- Set *Settings → Actions → General → Fork pull request workflows* to require
  approval for every outside contributor.
- Give the runner nothing it doesn't need: no cloud credentials, no network
  path into anything else.
