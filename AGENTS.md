# AGENTS.md

`gpuzap` cordons, drains and resets GPUs on one Linux host, the way `kubectl`
cordons and drains nodes. See [README.md](README.md) for the layout.

## Commands

`make help` lists every target. CI runs `make ci`, `make check-generate`,
`make test-root`, the test-kernel tests on each supported kernel and the e2e
tests per scenario, both built with `-cover`, then merges what every tier
covered into the run's summary (`make cover`). The `ci ok` job passes only
when every other job did; it is the one check to require.
Once a `v*` tag exists, `api ok` (`make apidiff`) fails a PR that breaks the
public API, unless the PR carries the `breaking-change` label.

```bash
make fmt               # gofumpt + goimports
make lint              # golangci-lint
make test              # go test -race, with and without -tags emulator
make build-emulator    # bin/gpuzap-emulator: the CLI plus the fakehost emulator
make ci                # check-tidy lint test build build-linux vuln actionlint
make apidiff           # public API breaks since the latest v* tag (APIDIFF_BASE=<ref>)
make test-root         # eBPF and systemd tests, as root, on Linux
make test-kernel       # linux/ tests as root in QEMU on 6.6 … stable (HVF on macOS, KVM on Linux)
make test-kernel KERNELS=6.6
make e2e               # Molecule scenarios in Ubuntu QEMU VMs (needs qemu, uv)
make e2e E2E_SCENARIOS=no-gpu
make cover             # unit + kernel + e2e coverage per package, alone and merged, into bin/cover
make cover KERNELS=6.6 E2E_SCENARIOS="hgx-h100-reset hgx-h200-reset"
make generate          # rebuild the eBPF objects after editing a *.bpf.c
```

## Releasing

A release is a signed `v*` tag on `main` whose section is in `CHANGELOG.md`.
git-cliff drafts that section from the `feat`, `fix` and `perf` subjects
(`make changelog` previews it); a maintainer edits it in the release PR.
Only the owner can push, move or delete a `v*` tag (the `release tags`
ruleset), and releases are immutable: GoReleaser publishes its draft once
every asset is up, and nothing changes after. A bad release is fixed by
the next version, never by retagging.

```bash
make release VERSION=v0.1.0-alpha      # or patch, minor, major, auto
```

`make release` opens the CHANGELOG PR, enables auto-merge (it merges once
`ci ok` and `api ok` pass), signs and pushes the tag on `main`, and waits
for `release.yml` to publish. Rerun after any stop (a failed check, Ctrl-C)
and it resumes from the first step not yet done: open PR, merge, tag or
publish. To edit the CHANGELOG section first, `make release-pr`, push the
edit to its PR, then `make release`.

## Rules

- gpuzap executes; it holds no policy. Whether and when to reset (Xid
  catalogs, retry budgets, health heuristics) belongs to the caller. gpuzap does
  what it is asked and returns an error when it cannot.
- Public API is deliberate. Every package outside `internal/` is public:
  `gpu` (interfaces and plain types only), `drain`, `linux/...`, and
  `vendors/<vendor>` (just `New` and `HolderPolicy`). Anything else goes under
  an `internal/` directory. Don't export a name a library user doesn't need.
- No `pkg/` directory: public packages sit at the path users import.
- A vendor is `vendors/<vendor>/host.go` plus one private package per GPU
  model under `vendors/<vendor>/internal/devices/`; copy
  `vendors/internal/skeleton`.
- eBPF programs are C (`*.bpf.c`) compiled by `bpf2go` through `go generate` (`make generate`); commit the generated
  `*_bpfel.go` and `*_bpfel.o`, which CI checks with `make check-generate`.
- A behaviour that starts at a kernel or driver version is an
  `internal/gate.Gate` with a public source, declared next to the code it
  decides (`internal/nvidiadrm.ResetAware`), never in `internal/gate`. Each
  vendor reports its driver's gates from `gpu.DriverReader`.
- An interface implemented several ways gets its own package: `<pkg>.go`
  declares the interface and its plain types, with no implementation, and
  each implementation is its own file, as in `drain/internal/kind` (`kind.go`,
  `pods.go`, `systemd_units.go`).
- Never name a directory `vendor/`: Go treats it as vendored modules.
- Reuse maintained libraries (cilium/ebpf, prometheus/procfs, go-systemd,
  cobra, testify) before writing your own.
- `internal/fakehost` and the `emulator` command are for development: the
  command builds only with `-tags emulator`, and release binaries never link it.
- Every behaviour `fakehost` or an e2e role fakes has a row in its
  `ASSUMPTIONS.md` with a public source, or is marked `unverified`.
- `internal/fakehost` fakes the whole `gpu.Host` in userspace; `e2e/` fakes only
  the vendor's driver under the real `vendors/` and `linux/` code. An e2e
  scenario is a profile (a shape of host), a GPU model and Go tests; every
  behaviour runs on every model. e2e tests sit in the lowest layer that has
  what they need (`e2e/tests/{driver,host,kubernetes}`) and share helpers
  through `e2e/internal/lib`. See `e2e/README.md`.
- An e2e Kubernetes node's pod network is Cilium, and only Cilium: no other
  CNI, k3s's flannel included.
- The project is independent: no references to any company's internal
  systems, hosts or tooling, in code, docs, commits or PRs.
- Tests are table-driven and use testify's `require`.
- A bug, found on a real host or anywhere else, is fixed in three steps:
  (1) a test that reproduces it, run and seen failing: an e2e scenario, new or
  tweaked, wherever the fakes can show it, its fake behaving as the real host
  did, with that behaviour's `ASSUMPTIONS.md` row; (2) the fix; (3) the same
  test run again and seen passing. Each bug so makes the fakes closer to real
  hosts.
- Comments: none by default; one line when the code cannot carry the *why*.

## Git

Every change lands on `main` through a PR, the owner's included: the ruleset
rejects direct pushes and has no bypass. A PR merges (squash or rebase) once
`ci ok` and `api ok` pass; no review is required. Several related PRs go
through a stack (`gh stack`). Commits are signed; subjects follow
`<type>(gpuzap) <summary>` with `type` one of `feat fix docs refactor test chore
perf build ci`.
