# Vendors

Every vendor in this module has the same shape. Copy
[`internal/skeleton`](internal/skeleton) to start one.

```
vendors/<vendor>/
  host.go                      public: New() returns a linux.Host, plus HolderPolicy()
  internal/devices/<model>/    private: one package per GPU model, implementing gpu.Device
```

Only `New` and `HolderPolicy` are public API; everything a vendor needs to get
there stays under its `internal/`. A model's reset behaviour (the `ResetGroup`
it reports, what `Reset` resets) needs a row in the vendor's `ASSUMPTIONS.md`
with a public source.

A vendor outside this module implements `gpu.DeviceLister` and `gpu.Device`
and calls `linux.NewHost`; see `ExampleNewHost` in package `linux`.
