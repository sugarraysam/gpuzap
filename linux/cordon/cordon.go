// Package cordon cordons device files with a cgroup v2 device program
// (cordon.bpf.c). Opening a cordoned device fails with EBUSY for every process
// in or below the cgroup the program is attached to, which by default is the
// root cgroup, so every process on the host. Exempt lets gpuzap's own reset
// through.
package cordon

//go:generate go tool -modfile=../../tools/go.mod bpf2go -cc $BPF2GO_CC -strip $BPF2GO_STRIP -tags linux -target bpfel -type device cordon cordon.bpf.c -- -I$BPF2GO_INCLUDE

const (
	DefaultPinDir = "/sys/fs/bpf/gpuzap"
	DefaultCgroup = "/sys/fs/cgroup"
)

// Cordoner keeps the cordoned devices in a BPF map pinned under PinDir, so a
// cordon outlives the gpuzap process that set it, until its lease lapses. The
// program is loaded on the first cordon and unloaded once nothing is cordoned.
type Cordoner struct {
	PinDir string
	Cgroup string
}
