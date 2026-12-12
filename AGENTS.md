# AGENTS.md

`gpuzap` cordons, drains and resets GPUs on one host, the way `kubectl` cordons
and drains nodes. It is a single static Go binary with no resident daemon.
Callers (a human, or a remediation controller over SSH) run one command and read
one result.

## Layout

| Path | Owns |
|---|---|
| `api/v1/` | The JSON contract: data types and trivial accessors, no I/O. Callers import this and nothing else. |
| `gpu/` | Vendor-neutral interfaces (`Vendor`, `Census`, `Gate`, `Evictor`, `Lock`) and GPU selection. |
| `engine/` | The cordon → drain → reset → verify → restore flow and the holder policy. |
| `emulator/` | A fake NVIDIA host that implements every `gpu` interface, with state on disk. |
| `lock/` | The host-wide operation lock (`flock`). |
| `internal/cli/` | Cobra commands and output printers. |
| `cmd/gpuzap/` | `main`. |
| `tools/` | Separate module pinning dev tools, run through `go tool -modfile=tools/go.mod`. |

## Commands

`make help` lists everything. CI runs the same targets.

```bash
make fmt      # gofumpt + goimports
make lint     # golangci-lint
make test     # go test -race
make ci       # check-tidy lint test build vuln actionlint
```

## Rules

- No imports of Kubernetes, Tailscale or any company code. Policy that is
  site-specific comes from config, not code.
- `api/v1` is a public contract. Add fields; never rename or repurpose one.
- Every command emits one result. With `-o json` it is a single JSON document on
  stdout, and the exit code is 0 whenever the command was understood: refusals
  and failures live in `phase` and `failureClass`, not in the exit code.
- Vendor code stays behind `gpu.Vendor`. Nothing outside a vendor package knows
  about `nvidia-smi`, NVML, `amd-smi` or majors.
- Develop against the emulator first (`--backend=emulator`). A behaviour the
  emulator fakes must match what real hardware does, or say that it is unverified.
- Tests are table-driven and use the standard library only.
- Comments: none by default; one line when the code cannot carry the *why*.
- Never add a top-level `vendor/` directory; Go treats it as vendored modules.

## Git

`main` takes direct pushes from the owner, no review required. Larger work goes
through stacked PRs (`gh stack`). Commits are signed; subjects follow
`<type>(gpuzap) <summary>` with `type` one of `feat fix docs refactor test chore
perf build ci`.
