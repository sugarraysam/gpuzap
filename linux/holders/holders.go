// Package holders finds the processes holding device files. On Linux, BPF
// iterators walk every process's open files and memory mappings inside the
// kernel and match them by device number, so a device node under another name
// (in a container, say) and a mapping whose fd was closed are both found.
package holders

//go:generate go tool -modfile=../../tools/go.mod bpf2go -cc $BPF2GO_CC -strip $BPF2GO_STRIP -tags linux -target bpfel -type record holders holders.bpf.c -- -I$BPF2GO_INCLUDE

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/prometheus/procfs"

	"github.com/sugarraysam/gpuzap/gpu"
)

// Finder needs root and Linux 6.6 or later with BTF. The zero Finder loads the
// iterators on every call; one from NewFinder loads them once and keeps them
// until Close, which suits a drain that polls.
type Finder struct {
	cache *cache
}

func NewFinder() Finder { return Finder{cache: &cache{}} }

// found is one process holding one device file, as the kernel reports it.
type found struct {
	pid  int
	file gpu.DeviceFile
}

// describeAll names each process once per device, from /proc.
func describeAll(fs procfs.FS, all []found) []gpu.Holder {
	type key struct {
		pid  int
		path string
	}
	seen := map[key]bool{}
	var holders []gpu.Holder
	for _, f := range all {
		k := key{f.pid, f.file.Path}
		if seen[k] {
			continue
		}
		seen[k] = true
		holders = append(holders, describe(fs, f.pid, f.file.Path))
	}
	slices.SortFunc(holders, func(a, b gpu.Holder) int {
		return cmp.Or(cmp.Compare(a.PID, b.PID), cmp.Compare(a.Path, b.Path))
	})
	return holders
}

func describe(fs procfs.FS, pid int, file string) gpu.Holder {
	h := gpu.Holder{PID: pid, Path: file}
	p, err := fs.Proc(pid)
	if err != nil {
		return h
	}
	h.Command, _ = p.Comm()
	if cgroups, err := p.Cgroups(); err == nil {
		for _, cg := range cgroups {
			unit, container := parseCgroup(cg.Path)
			h.Unit = cmp.Or(h.Unit, unit)
			h.Container = cmp.Or(h.Container, container)
		}
	}
	return h
}

var (
	containerScope = regexp.MustCompile(`^(?:cri-containerd|docker|crio|libpod)-([0-9a-f]{12,})\.scope$`)
	containerID    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// parseCgroup reads the systemd unit or container ID from a cgroup path, for
// both the systemd and the cgroupfs cgroup drivers. A container wins over a
// unit, since a unit inside a container is not the host's.
func parseCgroup(cgroup string) (unit, container string) {
	// The process may sit below its unit or scope: crun under CRI-O 1.36 runs it
	// in a "container" cgroup, and a unit with Delegate=yes makes its own.
	parts := strings.Split(cgroup, "/")
	for _, part := range slices.Backward(parts) {
		if m := containerScope.FindStringSubmatch(part); m != nil {
			return "", m[1]
		}
		if containerID.MatchString(part) {
			return "", part
		}
	}
	for _, part := range slices.Backward(parts) {
		if strings.HasSuffix(part, ".service") {
			return part, ""
		}
	}
	return "", ""
}
