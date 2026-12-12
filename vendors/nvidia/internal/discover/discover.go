// Package discover lists NVIDIA GPUs from what the driver publishes in procfs
// and the kernel in sysfs, without NVML (ASSUMPTIONS.md N1-N3).
package discover

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

const gpusDir = "proc/driver/nvidia/gpus"

type GPU struct {
	Model      string
	UUID       string
	PCIAddress string
	PCIDevice  uint16
	Minor      uint32
}

// List reads root, the host's / as an fs.FS, and returns the GPUs by minor.
func List(root fs.FS) ([]GPU, error) {
	entries, err := fs.ReadDir(root, gpusDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no NVIDIA driver loaded: %w", err)
	}
	if err != nil {
		return nil, err
	}
	gpus := make([]GPU, 0, len(entries))
	for _, e := range entries {
		g, err := read(root, e.Name())
		if err != nil {
			return nil, fmt.Errorf("gpu %s: %w", e.Name(), err)
		}
		gpus = append(gpus, g)
	}
	slices.SortFunc(gpus, func(a, b GPU) int { return cmp.Compare(a.Minor, b.Minor) })
	return gpus, nil
}

func read(root fs.FS, bdf string) (GPU, error) {
	info, err := fs.ReadFile(root, path.Join(gpusDir, bdf, "information"))
	if err != nil {
		return GPU{}, err
	}
	fields := map[string]string{}
	scan := bufio.NewScanner(strings.NewReader(string(info)))
	for scan.Scan() {
		if k, v, ok := strings.Cut(scan.Text(), ":"); ok {
			fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	g := GPU{Model: fields["Model"], UUID: fields["GPU UUID"], PCIAddress: fields["Bus Location"]}
	if g.PCIAddress == "" {
		g.PCIAddress = bdf
	}
	minor, err := strconv.ParseUint(fields["Device Minor"], 10, 32)
	if err != nil {
		return GPU{}, fmt.Errorf("device minor: %w", err)
	}
	g.Minor = uint32(minor)
	id, err := fs.ReadFile(root, path.Join("sys/bus/pci/devices", g.PCIAddress, "device"))
	if err != nil {
		return GPU{}, err
	}
	device, err := strconv.ParseUint(strings.TrimPrefix(strings.TrimSpace(string(id)), "0x"), 16, 16)
	if err != nil {
		return GPU{}, fmt.Errorf("pci device id: %w", err)
	}
	g.PCIDevice = uint16(device)
	return g, nil
}
