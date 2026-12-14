// Package nvidia is what every fake NVIDIA host shares, whatever its GPU model:
// the device files, the driver's daemons and the one holder a reset tolerates.
// Each GPU model is a subpackage.
package nvidia

import (
	"strconv"

	"github.com/sugarraysam/gpuzap/gpu"
)

const (
	Major = 195

	Persistenced  = "nvidia-persistenced.service"
	FabricManager = "nvidia-fabricmanager.service"
	DCGM          = "nvidia-dcgm.service"

	// ResetTolerates is the one command a reset ignores as a holder (ASSUMPTIONS.md A2).
	ResetTolerates = "nvidia-persistenced"
)

// Daemon is a systemd unit the driver install runs. OpensGPUs daemons open
// every GPU they are allowed to.
type Daemon struct {
	Unit      string
	Command   string
	OpensGPUs bool
}

func Daemons() []Daemon {
	return []Daemon{
		{Unit: Persistenced, Command: "nvidia-persistenced", OpensGPUs: true},
		{Unit: FabricManager, Command: "nv-fabricmanager"},
		{Unit: DCGM, Command: "nv-hostengine", OpensGPUs: true},
	}
}

// File is GPU index's device file (ASSUMPTIONS.md A1).
func File(index int) gpu.DeviceFile {
	return gpu.DeviceFile{Path: "/dev/nvidia" + strconv.Itoa(index), Major: Major, Minor: uint32(index)} //nolint:gosec // index < 248
}
