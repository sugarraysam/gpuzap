# What the e2e hosts assume

The e2e VMs run the real `vendors/` and `linux/` code. Where a profile needs a
GPU, only the vendor's driver is fake, with stand-ins for the daemons and pods
that hold it, shaped like those on real hosts. Every behaviour they fake is a
row here. **Status** as in [fakehost's table](../internal/fakehost/ASSUMPTIONS.md):
`docs`, `tested` or `unverified`.

| # | Behaviour | Status | Source |
|---|---|---|---|
