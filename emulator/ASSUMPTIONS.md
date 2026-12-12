# Emulator assumptions

Each behaviour the emulator fakes, and how sure we are that a real NVIDIA host
does the same. Status is `unverified`, `driver-source` (read in
open-gpu-kernel-modules) or `verified-on-<SKU> drv <version>`.

| # | Behaviour | Status |
|---|---|---|
| A1 | GPUs are `/dev/nvidiaN` on major 195, minor N; `nvidiactl` is 195:255; `nvidia-uvm` has a dynamic major. | driver-source |
| A2 | A reset fails while any process other than a vendor daemon holds `/dev/nvidiaN` of a GPU in the domain. | unverified |
| A3 | A process holding only `nvidiactl` / `nvidia-uvm` does not block a reset of a GPU it does not hold. | unverified |
| A4 | `nvidia-persistenced`, `nv-fabricmanager` and IMEX may stay running across a reset. | unverified |
| A5 | A kernel reference (peermem, dma-buf importer) blocks a reset. | unverified |
| A6 | A reset sets persistence mode, compute mode and the power limit back to driver defaults. | unverified |
| A7 | A reset clears a non-sticky Xid; the GPU keeps its UUID and BDF. | unverified |
| A8 | Hopper HGX resets one GPU at a time with Fabric Manager up; A100 HGX resets the whole baseboard. | unverified |
| A9 | `comm` is truncated to 15 bytes (`nvidia-persiste`, `nv-fabricmanage`). | verified (kernel `TASK_COMM_LEN`) |

The emulator's gate (a cordoned GPU refuses new opens) is what gpuzap will
enforce itself with an eBPF LSM program; it is not a driver behaviour.
