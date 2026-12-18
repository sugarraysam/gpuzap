# e2e

End-to-end tests: the release binary runs as root in QEMU VMs, through the
real `vendors/` and `linux/` code (BPF holders and cordon, systemd over D-Bus,
the CRI). A VM is built to look like one kind of GPU host. Where the host
needs a GPU, only the vendor's driver is fake; [ASSUMPTIONS.md](ASSUMPTIONS.md)
lists what it fakes.

```bash
make e2e                              # every scenario, E2E_JOBS (2) at a time
make e2e E2E_SCENARIOS=no-gpu         # one
E2E_ARCH=amd64 make e2e               # the other architecture, emulated (slow)
make e2e-scenarios                    # list them
make cover-e2e                        # with gpuzap built with -cover, its coverage into bin/cover/e2e
```

It needs `qemu` and [`uv`](https://docs.astral.sh/uv/). Guests run under HVF on
macOS and KVM on Linux; the cloud images are cached in `~/.cache/gpuzap-e2e`.
Every scenario runs on Ubuntu 24.04 (Linux 6.8) and Ubuntu 26.04 (Linux 7.0).

## The model

| Piece | Where | What it is |
|---|---|---|
| **Profile** | `profiles/<profile>.yml` | One shape of host: its vendor, GPU count and what runs on it, whatever the GPU model. Prepare builds it and records it, with the model, in `/etc/gpuzap-e2e/profile.json` for the tests. |
| **Model** | `roles/fake_<vendor>/vars/main.yml` | One GPU model of that vendor: a row of its model table (PCI device id, the driver's `Model` line). The scenario picks it (`E2E_MODEL`). |
| **Vendor** | `roles/fake_<vendor>/` | Only that vendor's driver, faked: what gpuzap reads and calls, nothing more. A profile with `vendor: none` loads no driver. |
| **Scenario** | `molecule/<scenario>/molecule.yml` | A profile (`E2E_PROFILE`), a model (`E2E_MODEL`) and the Go tests run against them (`E2E_RUN`, a `-test.run` regexp). One scenario is one CI job. |
| **Tests** | `tests/<layer>/*_test.go` | Table-driven Go tests, one package and binary per layer (below), built with `-tags e2e` by `make e2e-build` and run in the VM by `verify.yml`. They don't depend on the model. |
| **Lib** | `internal/lib/<package>` | What the tests share, one package per thing they drive (below). |
| **Holder** | `internal/gpuhold` | `gpu-hold`: holds GPUs open or mapped. Installed under a daemon's name, it acts as that daemon, so the kernel's comm matches the real one. |
| **Platforms** | `molecule/base.yml` | The Ubuntu releases every scenario runs on, and the playbooks they share. |

| Profile | The host |
|---|---|
| `no-gpu` | No GPU driver loaded |
| `hgx` | Eight GPUs under the NVIDIA driver, with persistenced, Fabric Manager and DCGM as host units |
| `hgx-k8s` | `hgx` as a Kubernetes node: k3s on containerd (with runc) and the systemd cgroup driver, Cilium as the pod network, and a device plugin offering `nvidia.com/gpu` |
| `hgx-k8s-containerd-k3s` | `hgx-k8s` with containerd at the address k3s and RKE2 give their embedded one |
| `hgx-k8s-crio` | `hgx-k8s` on CRI-O (with crun) instead of containerd |
| `hgx-k8s-operator` | `hgx-k8s` run by the GPU Operator: its device plugin and DCGM exporter, a standalone DCGM and a monitoring agent each hold every GPU |
| `hgx-modeset` | Eight GPUs under a 580 driver with a fake `nvidia_drm` loaded with `modeset=1`, and no host daemons |
| `hgx-modeset-595` | `hgx-modeset` on driver 595.44.02, whose nvidia-drm hold a reset no longer counts |

| Model (`E2E_MODEL`) | GPU |
|---|---|
| `h100-sxm5-80gb` | H100 SXM5 80GB, `10de:2330` |
| `h200-sxm-141gb` | H200 SXM 141GB, `10de:2335` |
| `b200` | B200, `10de:2901` |
| `b300-sxm6` | B300 SXM6, `10de:3182`, whose `Model` line reads `Unknown` |

A scenario is named `hgx-<model>-<behaviour>`, so the name says the host, the
GPU and what is checked; a behaviour that needs Kubernetes starts with `k8s-`.
Every behaviour runs on every model, except that the other runtimes (CRI-O, containerd at k3s's address) run on H100 alone. CI builds its matrix from the
`molecule/*/molecule.yml` files.

| Behaviour | Profile | Tests | H100 | H200 | B200 | B300 | Checks |
|---|---|---|---|---|---|---|---|
| `no-gpu` | `no-gpu` | `TestNoGPU` | | | | | Every command fails with a clear error and leaves no state behind when no GPU driver is loaded. |
| `discover` | `hgx` | `TestDiscover` | ✓ | ✓ | ✓ | ✓ | gpuzap finds the eight GPUs, their model, PCI functions, reset groups and device files. |
| `drain-units` | `hgx` | `TestHostDaemons`, `TestBlockingHolders`, `TestUnitFaults` | ✓ | ✓ | ✓ | ✓ | Drain stops DCGM and keeps persistenced and Fabric Manager; the last uncordon starts only what drain stopped, and uncordon has persistenced open a GPU it skipped, without a restart; a foreign service, a mapping alone or a bare process blocks a drain, stops nothing and blocks only its GPU; a unit that refuses to stop fails the drain and leaves the GPU cordoned; a unit that fails to start is started by the next uncordon. |
| `cordon` | `hgx` | `TestCordon*` | ✓ | ✓ | ✓ | ✓ | A cordon refuses new opens of that GPU alone, by any process or service, and leaves its holders be; uncordon reopens it and unpins the program; a drain killed mid-run leaves its cordon only until the lease lapses; a second run waits for the host lock, or gives up after `--lock-timeout`. |
| `reset` | `hgx` | `TestReset` | ✓ | ✓ | ✓ | ✓ | Reset refuses a GPU that is not cordoned or that DCGM still holds, resets the drained GPU alone with persistenced holding it, clears a fault a reset fixes, leaves a GPU that stays broken NotReady and cordoned, and a reset the driver fails resets nothing, leaves the GPU cordoned and succeeds when run again. |
| `k8s-drain-pods` | `hgx-k8s` | `TestPods` | ✓ | ✓ | ✓ | ✓ | On containerd: a pod given a GPU by the device plugin refuses a drain unless `--evict-pods` selects it; an evicted container restarts in place, backs off on `EBUSY` while its GPU is cordoned and gets the same GPU back after uncordon, and one that holds its GPU again before the last uncordon is left running; pods on other GPUs are untouched; a pod kept with `--keep-pods` makes the reset refuse; with the container runtime stopped or frozen, a drain refuses and stops nothing. |
| `k8s-containerd-k3s-drain-pods` | `hgx-k8s-containerd-k3s` | `TestPods` | ✓ | | | | The same with containerd where k3s and RKE2 run theirs. |
| `k8s-crio-drain-pods` | `hgx-k8s-crio` | `TestPods` | ✓ | | | | The same on CRI-O, whose crun nests a container's processes one cgroup deeper. |
| `k8s-operator-drain` | `hgx-k8s-operator` | `TestOperatorLayout` | ✓ | ✓ | ✓ | ✓ | Each operator pod blocks a drain, which names them all and stops none, unless `--evict-pods` selects every one; then they restart in place on the other GPUs and the GPU resets. |
| `modeset-reset` | `hgx-modeset` | `TestKernelModule` | ✓ | ✓ | ✓ | ✓ | On driver 580, nvidia_drm with `modeset=1` holds every GPU: a drain refuses and names `--unload-modules`; with it, the drain unloads nvidia_drm, the GPU resets, and the last uncordon loads nvidia_drm again with `modeset=Y`. |
| `modeset-595-reset` | `hgx-modeset-595` | `TestKernelModule` | ✓ | ✓ | ✓ | ✓ | On driver 595.44.02 the same nvidia_drm no longer stops a reset: `get host` shows the gate, and drain and reset go through with nvidia_drm loaded. |

The tests come in layers, each needing more of the host than the one before;
each layer is a Go package, and its tests only use the `internal/lib` packages:

| Layer | Needs | Tests |
|---|---|---|
| `tests/driver` | the vendor driver, or none | `TestDiscover`, `TestNoGPU`, `TestKernelModule` |
| `tests/host` | the driver and the vendor's host daemons | `TestHostDaemons`, `TestBlockingHolders`, `TestCordon*`, `TestReset`, `TestUnitFaults` |
| `tests/kubernetes` | the host as a Kubernetes node with a device plugin | `TestPods`, `TestOperatorLayout` |

| Lib package | Drives |
|---|---|
| `profile` | The profile the VM was built from, and every layer's `TestMain` |
| `gpuzap` | The program under test: runs it, parses its tables, reads what it leaves behind |
| `system` | systemd units and drop-ins, device files, `gpu-hold` holders, and the host daemons' reset between cases |
| `fakenvidia` | The fake driver's test controls: reset counts and injected faults |
| `kube` | kubectl, GPU pods and the node's container runtime |

`verify.yml` runs the scenario's `E2E_RUN` in every layer's binary; the test
names are unique across layers.

The playbooks every scenario shares:

| Playbook | Does |
|---|---|
| `create.yml`, `tasks/boot.yml` | Boot one VM per platform from its cloud image, with a cloud-init seed (`scripts/seed_iso.py`) |
| `prepare.yml` | Build the profile's host |
| `converge.yml` | Install `gpuzap` and the test binaries |
| `verify.yml` | Run the scenario's Go tests; fail if they fail or match none |
| `destroy.yml` | Stop the VMs and remove them |

## Add a behaviour

1. Write the tests in `tests/<layer>/<behaviour>_test.go`, in the lowest layer
   that has what they need, table-driven with testify's `require`. Each starts
   by checking the profile has what it needs (`system.NeedDaemons`,
   `kube.Need`, its vendor), never the model. A helper another test could use
   goes in `internal/lib`.
2. Add `molecule/hgx-<model>-<behaviour>/molecule.yml` for every model:

   ```yaml
   ---
   ansible:
     env:
       E2E_PROFILE: hgx
       E2E_MODEL: h100-sxm5-80gb
       E2E_RUN: ^TestX$$     # Molecule reads $ as a variable: write $$
   ```

3. Add a row to the behaviour table above. `make e2e E2E_SCENARIOS=<name>` runs one.

## Add a model, a profile or a vendor

A GPU model of a vendor that has a fake is a row in its model table
(`roles/fake_nvidia/vars/main.yml`: the PCI device id and the driver's `Model`
line), a row in the tests' expectations (`tests/driver/discover_test.go`), an
[ASSUMPTIONS.md](ASSUMPTIONS.md) row with its source, and one scenario per
behaviour naming it in `E2E_MODEL`. A model that resets differently also needs
that behaviour in the fake.

A profile is a new `profiles/<profile>.yml`, for a host of a new shape:

```yaml
---
profile:
  vendor: nvidia            # roles/fake_<vendor>, or none
  gpus: 8
  driver: "580.159.03"      # the version the fake driver reports (default 580.159.03)
  nvidia_drm: false         # load a fake nvidia_drm with modeset=1
  roles: []                 # what else runs on the host, in order
```

A vendor is a new `roles/fake_<vendor>/` that loads a fake of that vendor's
driver for the models its table lists: only what `vendors/<vendor>` reads and
calls (for AMD, `/dev/kfd`, the render nodes and `amd-smi`). Copy
`roles/fake_nvidia` and add its rows to ASSUMPTIONS.md.

## Debug a scenario

Keep its VMs and log in:

```bash
cd e2e
uv run molecule -c molecule/base.yml converge -s no-gpu
uv run molecule -c molecule/base.yml verify -s no-gpu
uv run molecule -c molecule/base.yml login -s no-gpu -h ubuntu2604
uv run molecule -c molecule/base.yml destroy -s no-gpu
```

`fake_nvidia`'s module is GPL-2.0, as a module using the kernel's PCI core must
be. It is built and loaded only in the test VMs and never ships with gpuzap.

A VM's console log is in `~/.ansible/tmp/molecule.*.<scenario>/vms/<platform>/console.log`.
