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
```

It needs `qemu` and [`uv`](https://docs.astral.sh/uv/). Guests run under HVF on
macOS and KVM on Linux; the cloud images are cached in `~/.cache/gpuzap-e2e`.
Every scenario runs on Ubuntu 24.04 and Ubuntu 26.04.

## The model

| Piece | Where | What it is |
|---|---|---|
| **Profile** | `profiles/<profile>.yml` | One kind of host: its vendor, GPU model and count, and what runs on it. Prepare builds it and records it in `/etc/gpuzap-e2e/profile.json` for the tests. |
| **Vendor** | `roles/fake_<vendor>/` | Only that vendor's driver, faked: what gpuzap reads and calls, nothing more. A profile with `vendor: none` loads no driver. |
| **Scenario** | `molecule/<scenario>/molecule.yml` | A profile (`E2E_PROFILE`) and the Go tests run against it (`E2E_RUN`, a `-test.run` regexp). One scenario is one CI job. |
| **Tests** | `tests/*_test.go` | Table-driven Go tests, built with `-tags e2e` by `make e2e-build` and run in the VM by `verify.yml`. |
| **Platforms** | `molecule/base.yml` | The Ubuntu releases every scenario runs on, and the playbooks they share. |

Scenarios are named `<profile>-<behaviour>`, so the name says both the host and
what is checked. CI builds its matrix from the `molecule/*/molecule.yml` files.

| Scenario | Profile | Checks |
|---|---|---|
| `no-gpu` | `no-gpu` | Every command fails with a clear error and leaves no state behind when no GPU driver is loaded. |

The playbooks every scenario shares:

| Playbook | Does |
|---|---|
| `create.yml`, `tasks/boot.yml` | Boot one VM per platform from its cloud image, with a cloud-init seed (`scripts/seed_iso.py`) |
| `prepare.yml` | Build the profile's host |
| `converge.yml` | Install `gpuzap` and the test binary |
| `verify.yml` | Run the scenario's Go tests; fail if they fail or match none |
| `destroy.yml` | Stop the VMs and remove them |

## Add a scenario

1. Write the tests in `tests/<profile>_<behaviour>_test.go`, table-driven with
   testify's `require`. Each starts by checking `profile` is the one it needs.
2. Add `molecule/<profile>-<behaviour>/molecule.yml`:

   ```yaml
   ---
   ansible:
     env:
       E2E_PROFILE: <profile>
       E2E_RUN: ^TestX$$     # Molecule reads $ as a variable: write $$
   ```

3. Add a row to the scenario table above. `make e2e E2E_SCENARIOS=<name>` runs it.

## Add a profile or a vendor

A profile is a new `profiles/<profile>.yml`; what it needs beyond the driver
goes in a role it names. A vendor is a new `roles/fake_<vendor>/` that loads a
fake driver for the models its profiles name, and a row in
[ASSUMPTIONS.md](ASSUMPTIONS.md) for each behaviour it fakes.

## Debug a scenario

Keep its VMs and log in:

```bash
cd e2e
uv run molecule -c molecule/base.yml converge -s no-gpu
uv run molecule -c molecule/base.yml verify -s no-gpu
uv run molecule -c molecule/base.yml login -s no-gpu -h ubuntu2604
uv run molecule -c molecule/base.yml destroy -s no-gpu
```

A VM's console log is in `~/.ansible/tmp/molecule.*.<scenario>/vms/<platform>/console.log`.
