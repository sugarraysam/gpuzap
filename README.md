# gpuzap

Cordon, drain and reset GPUs on a host, the way `kubectl` cordons and drains nodes.

| kubectl | gpuzap |
|---|---|
| Node | GPU (`gpu/0`, or its PCI address, UUID, index) |
| Pod on the node | Holder: a process, pod, systemd unit or kernel module with `/dev/nvidiaN` open |
| `cordon` | Gate new opens of the GPU; current holders keep running |
| `drain` | Cordon, evict allowlisted units (e.g. `nvidia-dcgm`), refuse on workloads |
| `uncordon` | Reopen the GPU, restart what drain evicted |
| — | `reset`: drain the whole reset domain, reset, verify, restore settings, uncordon |

A reset domain is every GPU a reset takes down together: one GPU on Hopper HGX,
the whole baseboard on A100 HGX. `reset` widens to it and says so.

## Try it without a GPU

The emulator is a fake 8x H100 host whose state lives in a file.

```bash
make build
export GPUZAP_BACKEND=emulator
./bin/gpuzap get
./bin/gpuzap emulator hold gpu/1 --pod ml/llm-0 --shared
./bin/gpuzap emulator fault gpu/3 --xid 79
./bin/gpuzap holders gpu/1 gpu/3
./bin/gpuzap reset gpu/3 --dry-run
./bin/gpuzap reset gpu/3
./bin/gpuzap reset gpu/1            # refused: WorkloadHoldsDevice
./bin/gpuzap emulator init --profile a100-hgx
./bin/gpuzap reset gpu/2            # widens to all eight GPUs
```

`-o json` prints one `gpuzap/v1` document (see [`api/v1`](api/v1/types.go)) and
exits 0 whenever the command was understood; refusals are in `phase` and
`failure.class`. Text output exits 1 when an operation fails.

## Develop

See [AGENTS.md](AGENTS.md). `make help` lists the targets; `make ci` is what CI runs.

## Status

Scaffolding. The NVIDIA backend, the eBPF gate, the transient systemd unit for
long resets and the VM bench are still to come. What the emulator assumes about
the driver is in [emulator/ASSUMPTIONS.md](emulator/ASSUMPTIONS.md).
